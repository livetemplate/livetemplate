package livetemplate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"mime/multipart"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/livetemplate/livetemplate/internal/send"
	"github.com/livetemplate/livetemplate/internal/session"
)

// sendUpdate sends an update that is no reply.
func (h *liveHandler) sendUpdate(conn *session.Connection, state any) error {
	return h.sendPage(conn, "", state, nil)
}

// contextApp writes down what the Context of each method has.
type contextApp struct{ *causeApp }

// ofRequest is the key of a value in the context of each request.
type ofRequest struct{}

type withValue struct{ LiveHandler }

func (h withValue) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.LiveHandler.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ofRequest{}, true)))
}

func (a contextApp) note(method string, ctx *Context) {
	line := fmt.Sprintf("%s action=%q kind=%s", method, ctx.Action(), ctx.connectKind)
	if ctx.Subscribe("secret/"+method) == nil { // the ACL says no without a request
		line += " topics"
	}
	for _, has := range []struct {
		name string
		it   bool
	}{
		{"uploads", ctx.uploads != nil}, {"schema", ctx.formSchema != nil}, {"HTTP", ctx.IsHTTP()},
		{"inRequest", ctx.shared.inRequest}, {"trust", ctx.trustForwardedHeaders}, {"values", ctx.Value(ofRequest{}) != nil},
		{"own", ctx.session.(*localSession).caller != 0 && !ctx.session.(*localSession).fromDispatched()}, {"dispatched", ctx.session.(*localSession).fromDispatched()},
	} {
		if has.it {
			line += " " + has.name
		}
	}
	if ctx.Submitter() != "" {
		line += " submitter=" + ctx.Submitter()
	}
	if ctx.Has("q") {
		line += " q=" + ctx.GetString("q")
	}
	if pageName(ctx) == "this" {
		a.add(&a.ran, line)
	}
}

func (a contextApp) Mount(s causeState, ctx *Context) (causeState, error) {
	a.note("Mount", ctx)
	a.mu.Lock()
	a.session = ctx.Session()
	a.mu.Unlock()
	return s, ctx.Subscribe("page/" + pageName(ctx))
}

func (a contextApp) Act(s causeState, ctx *Context) (causeState, error) {
	a.note("Act", ctx)
	return s, nil
}

func (a contextApp) UploadPhotoComplete(s causeState, ctx *Context) (causeState, error) {
	a.note("UploadPhotoComplete", ctx)
	return s, nil
}

func TestContextOfEachCause(t *testing.T) {
	t.Chdir(t.TempDir()) // for .uploads
	withQuery := func(name string) string {
		return fmt.Sprintf(`{"action":%q,"n":7,"submitter":"save","data":{"q":"new"}}`, name)
	}
	const (
		upgrade = "Mount action=\"\" kind=reconnect topics"
		post    = "Mount action=\"\" kind=action topics inRequest values"
	)
	for _, c := range []struct {
		name   string
		socket bool
		before func(*causeBrowser)
		do     func(*causeBrowser)
		want   []string
	}{
		{"action", true, nil, onSocket(withQuery("act")), []string{`Act action="act" kind=action topics uploads schema values own submitter=save q=new`}},
		{"link", true, nil, onSocket(withQuery(actionNavigate)), []string{upgrade + " uploads schema values own submitter=save q=new"}},
		{"remount after a link", true, onSocket(withQuery(actionNavigate)), remount, []string{upgrade + " schema values dispatched q=new"}},
		{"remount", true, nil, remount, []string{upgrade + " schema values dispatched"}},
		{"tab sync", true, nil, func(b *causeBrowser) { b.send("other", action("sync")) }, []string{upgrade + " schema values dispatched"}},
		{"push", true, nil, func(b *causeBrowser) {
			if err := b.app.session.TriggerAction("act", map[string]any{"q": "new"}); err != nil {
				b.Error(err)
			}
		}, []string{`Act action="act" kind=action schema dispatched q=new`}},
		{"end of an upload", true, startSocketUpload("photo"), endSocketUpload, []string{`UploadPhotoComplete action="upload_photo_complete" kind=action uploads values own`}},
		{"action over HTTP", false, nil, overHTTP(withQuery("act")), []string{post, `Act action="act" kind=action topics uploads schema HTTP inRequest trust values submitter=save q=new`}},
		{"end of an upload over HTTP", false, startHTTPUpload("photo"), endHTTPUpload, []string{post, `UploadPhotoComplete action="upload_photo_complete" kind=action topics uploads HTTP inRequest trust values`}},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				app := &causeApp{stored: newTableStore()}
				b := &causeBrowser{T: t, app: app, sockets: causeSockets{}}
				b.handler = withValue{Must(New("cause", WithParseText(causePage), WithUpgrader(b.sockets), WithAuthenticator(app), WithSessionStore(app),
					WithTopicACL(func(_, _ string, r *http.Request) (bool, error) { return r != nil, nil }), WithMessageRateLimit(0, 0),
					WithUpload("photo", UploadConfig{Mode: UploadModeDirect, External: uniqueAddress{}}),
				)).Handle(contextApp{app}, AsState(&causeState{}))}
				b.open("other")
				if c.socket {
					b.open("this")
				}
				if c.before != nil {
					c.before(b)
					synctest.Wait()
				}
				app.forget()
				c.do(b)
				synctest.Wait()
				app.mu.Lock()
				got := slices.Clone(app.ran)
				app.mu.Unlock()
				if !slices.Equal(got, c.want) {
					t.Errorf("\n got %q\nwant %q", got, c.want)
				}
				for _, s := range b.sockets {
					_ = s.Close()
				}
				if err := b.handler.Shutdown(context.Background()); err != nil {
					t.Error(err)
				}
			})
		})
	}
}

type fileErrorApp struct{}

func (fileErrorApp) Submit(s causeState, _ *Context) (causeState, error) {
	return s, MultiError{{Field: "scan", Message: "from the action"}}
}

// If the server refuses a file, and the action has an error at the same field, the page
// shows the error of the action.
func TestActionErrorAtTheFieldOfARefusedFile(t *testing.T) {
	h := Must(New("cause", append(onlyPDF, WithParseText(causePage))...)).Handle(fileErrorApp{}, AsState(&causeState{}))
	b := &causeBrowser{T: t, app: &causeApp{stored: newTableStore()}, handler: h}
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	file, err := form.CreateFormFile("scan", "cat.png")
	if err == nil {
		_, err = file.Write([]byte("hello"))
	}
	if err = errors.Join(err, form.Close()); err != nil {
		t.Fatal(err)
	}
	w := b.request(http.MethodPost, body.String(), "Content-Type", form.FormDataContentType(), "Accept", "application/json")
	if got := describe(w.Body.String()); got != `reply to "submit": {scan: from the action} full page` {
		t.Error(got)
	}
}

// bubble runs f with the pages of one browser. Their app is controller. opts are of New
// or of Handle.
func bubble(t *testing.T, controller any, state State, page string, f func(*causeBrowser), opts ...any) {
	ofNew, ofHandle := []Option{WithParseText(page)}, []HandleOption{}
	for _, opt := range opts {
		if o, ok := opt.(HandleOption); ok {
			ofHandle = append(ofHandle, o)
		} else {
			ofNew = append(ofNew, opt.(Option))
		}
	}
	synctest.Test(t, func(t *testing.T) {
		app := &causeApp{stored: newTableStore()}
		old := slog.Default()
		slog.SetDefault(slog.New(app))
		defer slog.SetDefault(old)
		b := &causeBrowser{T: t, app: app, sockets: causeSockets{}}
		b.handler = Must(New("bubble", append(ofNew, WithUpgrader(b.sockets), WithAuthenticator(app),
			WithSessionStore(app), WithOpenTopics(), WithMessageRateLimit(0, 0))...)).Handle(controller, state, ofHandle...)
		f(b)
		for _, s := range b.sockets {
			_ = s.Close()
		}
		if err := b.handler.Shutdown(context.Background()); err != nil {
			t.Error(err)
		}
	})
}

// gets waits for all work and checks the messages of the page "this". A message is its
// tree as JSON, and an error {"_general":...} if it has one.
func (b *causeBrowser) gets(what string, want ...string) {
	b.Helper()
	time.Sleep(time.Minute) // of the bubble
	synctest.Wait()
	var got []string
	for _, m := range b.sockets["this"].take() {
		var message struct {
			Tree  json.RawMessage
			Reset []string
			Meta  struct{ Errors map[string]string }
		}
		if err := json.Unmarshal([]byte(m), &message); err != nil {
			b.Fatal(err)
		}
		line := string(message.Tree)
		if len(message.Reset) > 0 {
			line += fmt.Sprint(" reset ", message.Reset)
		}
		if errs := listErrors(message.Meta.Errors); errs != "" {
			line += " error " + errs
		}
		got = append(got, line)
	}
	if !slices.Equal(got, want) {
		b.Errorf("%s:\n got %q\nwant %q", what, got, want)
	}
}

type inPlaceState struct {
	N     int            `lvt:"persist"`
	Marks map[string]int `lvt:"persist"`
	Text  string
}

type inPlaceApp struct{ events chan string }

func (inPlaceApp) Mark(s inPlaceState, _ *Context) (inPlaceState, error) {
	s.N, s.Marks["a"] = 9, 1
	return s, errors.New("no right")
}

func (inPlaceApp) Add(s inPlaceState, _ *Context) (inPlaceState, error) {
	s.N++
	return s, nil
}

func (a inPlaceApp) Watch(s inPlaceState, ctx *Context) (inPlaceState, error) {
	Stream(ctx, "news", func(context.Context) (<-chan string, error) { return a.events, nil }, func(s inPlaceState, event string) (inPlaceState, error) {
		ctx.ResetField(event)
		s.Text = event
		if event == "bad" {
			return s, errors.Join(ctx.Publish("all", "add", nil), errors.New("no news"))
		}
		return s, nil
	})
	return s, nil
}

const inPlacePage = `<p>{{.N}}</p><p>{{.Marks.a}}</p><p>{{.Text}}</p>`

// The method failed, so core drops the data that it returned. A map that the method changed
// in place is a part of the old data too. So this change stays, and the next save has it.
func TestErrorAfterAChangeInPlace(t *testing.T) {
	bubble(t, inPlaceApp{}, AsState(&inPlaceState{Marks: map[string]int{"a": 0}}), inPlacePage, func(b *causeBrowser) {
		b.open("this")
		b.sockets["this"].take()
		b.app.forget()
		stored := func() string { return b.app.kept("browser") }
		before := stored()
		b.send("this", action("mark"))
		b.gets("the error", `{"1":"1"} error _general: no right`)
		if stored() != before {
			t.Errorf("the store has %s after the error, want %s", stored(), before)
		}
		b.send("this", action("add"))
		b.gets("the next action", `{"0":"1"}`)
		if got := stored(); !strings.Contains(got, `"a":1`) || !strings.Contains(got, `:1,`) {
			t.Errorf("the store has %s after the next action", got)
		}
	})
}

// An error of an action or of an event does not end a stream that already runs. What the
// bad event asked for does not go out with a later one.
func TestErrorDoesNotEndAStream(t *testing.T) {
	a := inPlaceApp{}
	bubble(t, &a, AsState(&inPlaceState{Marks: map[string]int{}}), inPlacePage, func(b *causeBrowser) {
		a.events = make(chan string)
		b.open("this")
		b.sockets["this"].take()
		b.send("this", action("watch"))
		b.gets("the start", `{}`)
		b.send("this", action("mark"))
		b.gets("an error of an action", `{"1":"1"} error _general: no right`)
		a.events <- "bad"
		b.gets("an error of an event")
		a.events <- "good"
		b.gets("a good event", `{"2":"good"} reset [good]`)
		if got := b.app.logged; !slices.Equal(got, []string{`WARN Stream apply failed error=stream "news": no news`}) {
			t.Errorf("the log has %q", got)
		}
	})
}

type noConnectApp struct{ inPlaceApp }

func (a noConnectApp) OnConnect(s inPlaceState, ctx *Context) (inPlaceState, error) {
	s, _ = a.Watch(s, ctx)
	return s, errors.Join(ctx.Publish("all", "add", nil), errors.New("no feed"))
}

func (a noConnectApp) Mount(s inPlaceState, ctx *Context) (inPlaceState, error) {
	return s, ctx.Subscribe("all")
}

// OnConnect failed, so nothing that it asked for happens. The page still works.
func TestErrorInOnConnect(t *testing.T) {
	a := &noConnectApp{}
	bubble(t, a, AsState(&inPlaceState{Marks: map[string]int{}}), inPlacePage, func(b *causeBrowser) {
		a.events = make(chan string, 1)
		a.events <- "good"
		b.open("this")
		b.sockets["this"].take()
		b.open("other") // it would publish to the page
		b.gets("a connection without its stream")
		b.send("this", action("add"))
		b.gets("an action", `{"0":"1"}`)
		if want := "WARN OnConnect failed error=no feed"; !slices.Equal(b.app.logged, []string{want, want}) {
			t.Errorf("the log has %q", b.app.logged)
		}
	})
}

// fieldErrors is what some libraries for validation return.
type fieldErrors map[string]error

func (fieldErrors) Error() string { return "the form has errors" }

type asyncErrorApp struct{ errs map[string]error }

func (asyncErrorApp) Mount(s notesState, ctx *Context) (notesState, error) {
	return s, ctx.Subscribe("all")
}

func (a asyncErrorApp) Load(s notesState, ctx *Context) (notesState, error) {
	which := ctx.GetString("which")
	Async(ctx, soon, func(s notesState, _ string, _ error) (notesState, error) { return s, a.errs[which] })
	return s, nil
}

func (asyncErrorApp) Heard(s notesState, ctx *Context) (notesState, error) {
	s.Text += "."
	return s, nil
}

// The user sees the error of an Async as the one of an action: at its field, and until the
// next action.
func TestErrorOfAnAsync(t *testing.T) {
	app := asyncErrorApp{map[string]error{
		"field":  NewFieldError("title", errors.New("too long")),
		"fields": MultiError{{Field: "title", Message: "too long"}, {Field: "note", Message: "is empty"}},
		"map":    fmt.Errorf("save: %w", fieldErrors{"title": errors.New("too long")}),
		"plain":  errors.New("the archive is closed"),
	}}
	bubble(t, app, AsState(&notesState{}), `<p>{{.Text}}</p><p>{{.lvt.Error "title"}}</p><p>{{.lvt.Error "note"}}</p><p>{{.lvt.Error "_general"}}</p>`, func(b *causeBrowser) {
		b.open("this")
		b.sockets["this"].take()
		heard := ""
		for _, c := range []struct{ which, shown, hidden string }{
			{"field", `{"1":"too long"}`, `{"1":""}`},
			{"fields", `{"1":"too long","2":"is empty"}`, `{"1":"","2":""}`},
			{"map", `{"1":"too long"}`, `{"1":""}`},
			{"plain", `{"3":"the archive is closed"}`, `{"3":""}`},
		} {
			b.send("this", fmt.Sprintf(`{"action":"load","data":{"which":%q}}`, c.which))
			b.gets("the error "+c.which, `{}`, c.shown)
			if err := b.handler.Publish("all", "heard", nil); err != nil {
				t.Fatal(err)
			}
			heard += "."
			b.gets("a push after "+c.which, fmt.Sprintf(`{"0":%q}`, heard))
			b.send("this", action("submit"))
			b.gets("an action after "+c.which, c.hidden)
		}
	})
}

type brokenState struct {
	N    int
	Rows []int
	At   int
}

// brokenApp has a page that needs one row more than At.
type brokenApp struct {
	events chan int
}

func (*brokenApp) Mount(s brokenState, ctx *Context) (brokenState, error) {
	s.Rows = []int{1}
	return s, ctx.Subscribe("all")
}

func (*brokenApp) Spoil(s brokenState, _ *Context) (brokenState, error) { s.At = 1; return s, nil }
func (*brokenApp) Mend(s brokenState, _ *Context) (brokenState, error)  { s.At = 0; return s, nil }
func (*brokenApp) Add(s brokenState, _ *Context) (brokenState, error)   { s.N++; return s, nil }

// Load has a result that sets At, "after" some seconds.
func (*brokenApp) Load(s brokenState, ctx *Context) (brokenState, error) {
	after, at := time.Duration(ctx.GetInt("after"))*time.Second, ctx.GetInt("at")
	Async(ctx, func(context.Context) (int, error) { time.Sleep(after); return at, nil }, func(s brokenState, at int, _ error) (brokenState, error) {
		s.At = at
		return s, nil
	})
	return s, nil
}

func (a *brokenApp) Watch(s brokenState, ctx *Context) (brokenState, error) {
	Stream(ctx, "news", func(context.Context) (<-chan int, error) { return a.events, nil }, func(s brokenState, at int) (brokenState, error) {
		s.N++
		s.At = at
		return s, nil
	})
	return s, nil
}

const (
	brokenApps = `<p>{{.N}}</p><p>{{index .Rows .At}}</p><p>{{.lvt.Pending}}</p><p>{{.lvt.Error "_general"}}</p>`
	told       = `{"type":"error","code":"render","message":"` + pageErrorText + `"`
)

func loadAt(n, after, at int) string {
	return fmt.Sprintf(`{"action":"load","n":%d,"data":{"after":%d,"at":%d}}`, n, after, at)
}

// raw waits for all work and gives the messages of the page "this".
func (b *causeBrowser) raw(what string, wait time.Duration, want ...string) {
	b.Helper()
	time.Sleep(wait)
	synctest.Wait()
	if got := b.sockets["this"].take(); !slices.Equal(got, want) {
		b.Errorf("%s:\n got %q\nwant %q", what, got, want)
	}
}

func onBrokenPage(t *testing.T, f func(*brokenApp, *causeBrowser)) {
	a := &brokenApp{}
	bubble(t, a, AsState(&brokenState{}), brokenApps, func(b *causeBrowser) {
		a.events = make(chan int)
		b.open("this")
		b.sockets["this"].take()
		f(a, b)
	})
}

// If no action caused the error of the template, the browser hears of it one time, until an
// update works again.
func TestTemplateErrorOnce(t *testing.T) {
	onBrokenPage(t, func(a *brokenApp, b *causeBrowser) {
		b.send("this", `{"action":"watch"}`)
		b.raw("the start", 0, `{"tree":{},"meta":{"success":true,"errors":{},"action":"watch"}}`)
		send := func(at, times int) {
			for range times {
				a.events <- at
			}
		}
		send(1, 10)
		b.raw("10 events with which the page has an error", 0, told+`}`)
		send(0, 1)
		b.raw("a good event", 0, `{"tree":{"0":"11"}}`)
		send(1, 2)
		b.raw("the next error", 0, told+`}`)
		b.send("this", `{"action":"add","n":3}`)
		b.raw("an action gets its own answer", 0, `{"tree":{},"meta":{"success":false,"errors":{"_general":"`+pageErrorText+`"},"action":"add"},"answers":3}`)
		send(1, 1)
		b.raw("the error did not end", 0)
	})
}

// The page says "Loading" as long as an Async runs, and it ends also if the template has an
// error.
func TestLoadingEnds(t *testing.T) {
	loading := func(n int) string {
		return fmt.Sprintf(`{"tree":{"2":"true"},"meta":{"success":true,"errors":{},"action":"load"},"answers":%d}`, n)
	}
	onBrokenPage(t, func(a *brokenApp, b *causeBrowser) {
		b.send("this", loadAt(1, 1, 0))
		b.raw("the first Async", 0, loading(1))
		b.send("this", loadAt(2, 3, 1))
		b.raw("the second Async", 0, `{"tree":{},"meta":{"success":true,"errors":{},"action":"load"},"answers":2}`)
		b.raw("the first result", 2*time.Second, `{"tree":{},"answers":1}`)
		if err := b.handler.Publish("all", "add", nil); err != nil {
			t.Fatal(err)
		}
		b.raw("a push", 0, `{"tree":{"0":"1"}}`)
		b.raw("the second result, with which the page has an error", 2*time.Second, told+`,"answers":2}`, `{"tree":{"2":"false","3":"`+pageErrorText+`"}}`)
		b.send("this", `{"action":"mend","n":3}`)
		b.raw("a good action", 0, `{"tree":{"3":""},"meta":{"success":true,"errors":{},"action":"mend"},"answers":3}`)

		b.send("this", loadAt(4, 2, 1))
		b.raw("one more Async", 0, loading(4))
		if err := b.handler.Publish("all", "spoil", nil); err != nil {
			t.Fatal(err)
		}
		b.raw("a push with which the page has an error", 0, told+`}`)
		b.raw("the result, when the page already had an error", 3*time.Second, told+`,"answers":4}`, `{"tree":{"2":"false","3":"`+pageErrorText+`"}}`)
		b.send("this", `{"action":"mend","n":5}`)
		b.raw("a good action after it", 0, `{"tree":{"3":""},"meta":{"success":true,"errors":{},"action":"mend"},"answers":5}`)
	})
}

// A fault of core in the update of an action does not start its Async. So "Loading" is not
// on the next page.
func TestLoadingAfterAFaultOfCore(t *testing.T) {
	onBrokenPage(t, func(a *brokenApp, b *causeBrowser) {
		old := encodeCheck
		encodeCheck = func(changes, send.Cause, uint64, []byte) { panic("a fault of core") }
		b.send("this", loadAt(1, 1, 0))
		synctest.Wait()
		encodeCheck = old
		b.gets("the fault", `{} error _general: `+panicText)
		b.send("this", action(actionFull))
		synctest.Wait()
		if got := strings.Join(b.sockets["this"].take(), ""); !strings.Contains(got, `"2":"false"`) {
			t.Errorf("the next page is %s, want no Loading", got)
		}
	})
}

type storedText struct {
	Text string `lvt:"persist"`
}

type storedTextApp struct{}

func (storedTextApp) Load(s storedText, ctx *Context) (storedText, error) {
	Async(ctx, soon, func(s storedText, _ string, _ error) (storedText, error) {
		s.Text = "done"
		return s, nil
	})
	return s, nil
}

// The store has a panic at the save of the result.
func TestLoadingAfterAPanicOfTheStore(t *testing.T) {
	bubble(t, storedTextApp{}, AsState(&storedText{}), `<p>{{.Text}}</p><p>{{.lvt.Pending}}</p>`, func(b *causeBrowser) {
		b.open("this")
		b.sockets["this"].take()
		b.send("this", action("load"))
		synctest.Wait()
		b.app.breakNext("Set")
		b.gets("the action and its result", `{"1":"true"}`, `{"0":"done","1":"false"}`)
		if !slices.Equal(b.app.logged, []string{logPanic + "SessionStore.Set"}) {
			t.Errorf("the log has %q", b.app.logged)
		}
	})
}
