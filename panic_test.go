package livetemplate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"iter"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gorilla/websocket"
	"github.com/livetemplate/livetemplate/internal/send"
	"github.com/livetemplate/livetemplate/internal/uploadtypes"
	"github.com/livetemplate/livetemplate/pubsub"
)

// panicApp is all code of an app that core calls. The call that breakNext names panics.
type panicApp struct {
	causeApp
	pubsub.Broadcaster
	stacks []string
}

func (a *panicApp) Handle(ctx context.Context, r slog.Record) error {
	r.Attrs(func(attr slog.Attr) bool {
		if attr.Key == "stack" {
			a.add(&a.stacks, attr.Value.String())
		}
		return true
	})
	return a.causeApp.Handle(ctx, r)
}

func (a *panicApp) Mount(s causeState, ctx *Context) (causeState, error) {
	a.panicIn("Mount")
	return s, errors.Join(ctx.Subscribe("all"), ctx.Subscribe("room/*"))
}

func (a *panicApp) OnConnect(s causeState, _ *Context) (causeState, error) {
	a.panicIn("OnConnect")
	return s, nil
}

func (a *panicApp) OnDisconnect() { a.panicIn("OnDisconnect") }

// brokenText panics when somebody reads it, as the text of a nil *MyError does.
type brokenText struct{ a *panicApp }

func (e brokenText) Error() string { e.a.panicIn("Error text"); return "" }

// givesBrokenText is true for one call, also if two pages run Sync at the same moment.
func (a *panicApp) givesBrokenText() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.broken != "Error" {
		return false
	}
	a.broken = "Error text"
	return true
}

func (a *panicApp) Sync(s causeState, ctx *Context) (causeState, error) {
	a.panicIn("Sync")
	if a.givesBrokenText() {
		return s, brokenText{a}
	}
	return a.causeApp.Sync(s, ctx)
}

func (a *panicApp) Work(s causeState, ctx *Context) (causeState, error) {
	Async(ctx, func(context.Context) (string, error) { a.panicIn("Async work"); return soon(ctx) },
		func(s causeState, _ string, err error) (causeState, error) {
			a.panicIn("Async result")
			s.Text = fmt.Sprint("result ", err)
			s.Stored++
			return s, nil
		})
	Stream(ctx, "events", func(ctx context.Context) (<-chan string, error) { a.panicIn("Stream source"); return events(ctx) },
		func(s causeState, _ string) (causeState, error) { a.panicIn("Stream event"); return s, nil })
	return s, nil
}

func (a *panicApp) OnUpload(*UploadPart, *Context) error { a.panicIn("OnUpload"); return nil }

func (a *panicApp) Submit(s causeState, _ *Context) (causeState, error) { return s, nil }

func (a *panicApp) Guard(ctx *Context) error { a.panicIn("Guard"); return a.causeApp.Guard(ctx) }

func (a *panicApp) Identify(r *http.Request) (string, error) {
	a.panicIn("Identify")
	if r.Header.Get("X-Stranger") != "" {
		return "", errors.New("who is it")
	}
	if !WSIsUpgrade(r) {
		return "", nil
	}
	return "ann", nil
}

func (a *panicApp) GetSessionGroup(*http.Request, string) (string, error) {
	a.panicIn("GetSessionGroup")
	return "browser", nil
}

func (a *panicApp) WWWAuthenticate() string { a.panicIn("WWWAuthenticate"); return "Basic" }

func (a *panicApp) Get(ctx context.Context, session, page string) ([]byte, int64, error) {
	if session == directKey("browser") {
		a.panicIn("Get of the addresses")
	}
	return a.causeApp.Get(ctx, session, page)
}

func (a *panicApp) Delete(context.Context, string) error { a.panicIn("Delete"); return nil }

func (a *panicApp) List(context.Context) ([]string, error) {
	a.panicIn("List")
	return []string{"browser"}, nil
}

func (a *panicApp) Presign(e *UploadEntry) (UploadMeta, error) {
	a.panicIn("Presign")
	return uniqueAddress{}.Presign(e)
}

func (a *panicApp) resolve(_ string, declared uploadtypes.UploadConfig) uploadtypes.UploadConfig {
	a.panicIn("UploadResolver")
	return declared
}

func (a *panicApp) allows(string, string, *http.Request) (bool, error) {
	a.panicIn("TopicACL")
	return true, nil
}

func (a *panicApp) isOurs(*http.Request) bool { a.panicIn("CheckOrigin"); return true }

func (a *panicApp) ServeHTTP(http.ResponseWriter, *http.Request) { a.panicIn("not found page") }

type panicUpgrader struct {
	causeSockets
	app *panicApp
}

func (u panicUpgrader) Upgrade(w http.ResponseWriter, r *http.Request, h http.Header) (WSConn, error) {
	u.app.panicIn("Upgrade")
	return u.causeSockets.Upgrade(w, r, h)
}

// The broadcaster. A name with "End" is for the end of a subscription.
func (a *panicApp) told(call string) error { a.panicIn(call); return nil }

func (a *panicApp) Start() error                                                 { return nil }
func (a *panicApp) RegisterServerActionHandler(pubsub.ServerActionHandler) error { return nil }
func (a *panicApp) RegisterGroupActionHandler(pubsub.GroupActionHandler) error   { return nil }
func (a *panicApp) RegisterTopicActionHandler(pubsub.GroupActionHandler) error   { return nil }
func (a *panicApp) PublishGroupAction(string, string, map[string]any) error {
	return a.told("group publish")
}
func (a *panicApp) PublishToTopic(string, string, map[string]any) error {
	return a.told("topic publish")
}
func (a *panicApp) SubscribeToServerAction(string) error     { return a.told("user") }
func (a *panicApp) UnsubscribeFromServerAction(string) error { return a.told("user End") }
func (a *panicApp) SubscribeToGroupAction(string) error      { return a.told("group") }
func (a *panicApp) UnsubscribeFromGroupAction(string) error  { return a.told("group End") }
func (a *panicApp) SubscribeToTopicChannel(string) error     { return a.told("topic") }
func (a *panicApp) UnsubscribeFromTopicChannel(string) error { return a.told("topic End") }
func (a *panicApp) SubscribeToTopicPattern(string) error     { return a.told("pattern") }
func (a *panicApp) UnsubscribeFromTopicPattern(string) error { return a.told("pattern End") }

// directList is a list of old addresses, as the SessionStore has it.
func directList(count int) string {
	return `"` + strings.Repeat("a", count*directHashSize) + `"`
}

func TestPanicOfTheApp(t *testing.T) {
	t.Chdir(t.TempDir()) // for .uploads
	connect := func(b *causeBrowser) { b.open("late") }
	leave := func(b *causeBrowser) { _ = b.sockets["other"].Close() }
	post := func(b *causeBrowser) { b.postRaw(action("sync")) }
	click := onSocket(action("sync"))
	work := onSocket(action("work"))
	const mountFails, storeFails, refusedStart = "500 " + mountFailed, "500 " + panicText, "upload photo: cat.png is refused: " + panicText
	for _, c := range []struct {
		breaks string // the call that panics
		do     func(*causeBrowser)
		logged string // the name of the call in the log
		shows  string // a part of what the browser gets
	}{
		{"Mount", post, "Mount", mountFails},
		{"Mount", connect, "Mount", "late: closed"},
		{"Mount", func(b *causeBrowser) { _ = b.handler.Remount("all") }, "Mount", ""},
		{"OnConnect", connect, "OnConnect", "late: reply"},
		{"OnDisconnect", leave, "OnDisconnect", ""},
		{"Sync", click, "sync", `(n=7): {_general: ` + panicText + `}`},
		{"Sync", post, "sync", `200 reply to "sync": {_general: ` + panicText + `}`},
		{"Sync", asForm("sync"), "sync", "500 HTML"},
		{"Sync", func(b *causeBrowser) { _ = b.handler.Publish("all", "sync", nil) }, "sync", ""},
		{"Error", click, "sync", `(n=7): {_general: ` + panicText + `}`},
		{"Error", post, "sync", `200 reply to "sync": {_general: ` + panicText + `}`},
		{"Error", asForm("sync"), "sync", "500 HTML"},
		{"Error", func(b *causeBrowser) { _ = b.handler.Publish("all", "sync", nil) }, "sync", ""},
		{"Guard", click, "WithActionGuard", panicText},
		{"Guard", onSocket(fmt.Sprintf(startUpload, "photo")), "WithActionGuard", refusedStart},
		{"Guard", startOverHTTP(fmt.Sprintf(startUpload, "photo")), "WithActionGuard", "200 " + refusedStart},
		{"Identify", post, "Authenticator.Identify", "401 Unauthorized"},
		{"Identify", connect, "Authenticator.Identify", ""},
		{"GetSessionGroup", post, "Authenticator.GetSessionGroup", "500 Internal server error"},
		{"WWWAuthenticate", func(b *causeBrowser) { b.postRaw("", "X-Stranger", "yes") }, "Authenticator.WWWAuthenticate", "401 Unauthorized"},
		{"Upgrade", connect, "WSUpgrader", ""},
		{"CheckOrigin", post, "CheckOrigin", "403 Forbidden"},
		{"TopicACL", post, "TopicACL", mountFails},
		{"TopicACL", connect, "TopicACL", "late: error topic_forbidden"},
		{"not found page", refused(ErrNotFound, asForm("sync")), "WithNotFoundHandler", "404 404 page not found"},

		{"Get", post, "SessionStore.Get", storeFails},
		{"Get", asForm("sync"), "SessionStore.Get", storeFails},
		{"Get", connect, "SessionStore.Get", "late: closed"},
		{"Get of the addresses", onSocket(fmt.Sprintf(startUpload, "photo")), "SessionStore.Get", "this: upload photo: cat.png"},
		{"Get of the addresses", startOverHTTP(fmt.Sprintf(startUpload, "photo")), "SessionStore.Get", "cat.png is refused: " + cannotTakeUpload},
		{"Set", click, "SessionStore.Set", "synced=2"},
		{"Set", post, "SessionStore.Set", "200 reply to \"sync\": full page"},
		{"Delete", func(b *causeBrowser) {
			b.app.stored.rows[[2]string{directKey("browser"), directListPage}] = tableRow{1, directList(maxDirectFiles)}
			onSocket(fmt.Sprintf(startUpload, "photo"))(b)
		}, "SessionStore.Delete", "upload photo: cat.png"},
		{"List", func(b *causeBrowser) {
			h := b.handler.(*liveHandler)
			h.httpPages.Store("browser", &httpPage{page: h.config.Template.NewPage()})
			h.sweepStaleHTTPPages()
			if _, ok := h.httpPages.Load("browser"); !ok {
				b.Error("the page of a browser is gone")
			}
		}, "SessionStore.List", ""},

		{"Presign", onSocket(fmt.Sprintf(startUpload, "photo")), "Presigner", refusedStart},
		{"Presign", startOverHTTP(fmt.Sprintf(startUpload, "photo")), "Presigner", refusedStart},
		{"OnUpload", withFile("application/json"), "OnUpload", "{scan: " + panicText + "}"},
		{"UploadResolver", connect, "UploadResolver", "late: reply"},

		{"Async work", work, "Async", "text=result " + panicText},
		{"Async result", work, "Async", "push (n=7):"},
		{"", func(b *causeBrowser) { work(b); synctest.Wait(); b.app.breakNext("Set") }, "SessionStore.Set", "stored=1 text=result &lt;nil&gt; loading=false"},
		{"Stream source", work, "Stream", "text=result &lt;nil&gt;"},
		{"Stream event", work, "Stream", "text=result &lt;nil&gt;"},

		{"group", connect, pubSubCall, "late: reply"},
		{"group End", leave, pubSubCall, ""},
		{"group publish", click, pubSubCall, "synced=2"},
		{"user", connect, pubSubCall, "late: reply"},
		{"user End", leave, pubSubCall, ""},
		{"topic", connect, pubSubCall, "late: reply"},
		{"topic End", leave, pubSubCall, ""},
		{"topic publish", func(b *causeBrowser) { _ = b.handler.Publish("all", "heard", nil) }, pubSubCall, "text=heard"},
		{"pattern", connect, pubSubCall, "late: reply"},
		{"pattern End", leave, pubSubCall, ""},
	} {
		t.Run(c.breaks+" shows "+c.shows, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				app := &panicApp{causeApp: causeApp{stored: newTableStore()}}
				old := slog.Default()
				slog.SetDefault(slog.New(app))
				defer slog.SetDefault(old)
				b := &causeBrowser{T: t, app: &app.causeApp, sockets: causeSockets{}}
				b.handler = Must(New("panic", WithParseText(causePage), WithUpgrader(panicUpgrader{b.sockets, app}), WithAuthenticator(app),
					WithSessionStore(app), WithPubSubBroadcaster(app), WithTopicACL(app.allows), WithUploadResolver(app.resolve),
					WithUpload("photo", UploadConfig{Mode: UploadModeDirect, External: app}), WithUpload("scan", UploadConfig{Mode: UploadModeProxied}),
				)).Handle(app, AsState(&causeState{}), WithActionGuard(app.Guard), WithNotFoundHandler(app))
				b.handler.(*liveHandler).config.OriginCheck = app.isOurs
				b.open("this")
				b.open("other")
				click(b)
				synctest.Wait()
				b.take()
				app.forget()
				list := directKey("browser")
				app.stored.rows[[2]string{list, directListPage}] = tableRow{1, directList(1)}
				stored := app.kept("browser") + app.kept(list)

				app.breakNext(c.breaks)
				c.do(b)
				time.Sleep(10 * time.Second)
				synctest.Wait()
				got := b.take()
				if app.broken != "" {
					t.Errorf("nothing called %s", app.broken)
				}
				isStranger := func(line string) bool { return strings.HasSuffix(line, "who is it") }
				if want := []string{logPanic + c.logged}; !slices.Equal(slices.DeleteFunc(app.logged, isStranger), want) {
					t.Errorf("the log has %q, want %q", app.logged, want)
				}
				if len(app.stacks) != 1 || !strings.Contains(app.stacks[0], "panicIn") {
					t.Errorf("the log has the stacks %q", app.stacks)
				}
				if !strings.Contains(got, c.shows) || strings.Contains(got, "boom") {
					t.Errorf("the browser gets %s, want %q", got, c.shows)
				}
				if now := app.kept("browser") + app.kept(list); c.logged == "SessionStore.Get" && now != stored {
					t.Errorf("the store has %s, want %s", now, stored)
				}

				app.set(nil, "")
				if got := describe(b.ask(action("sync"))); !strings.Contains(got, `reply to "sync" (n=7): synced=`) && !strings.Contains(got, "full page") {
					t.Errorf("the next action gets %s", got)
				}
				if w := b.postJSON(action("sync")); w.Code != 200 || !strings.Contains(w.Body.String(), `"success":true`) {
					t.Errorf("the next action over HTTP gets %d %s", w.Code, w.Body)
				}
				for _, s := range b.sockets {
					_ = s.Close()
				}
				if err := b.handler.Shutdown(t.Context()); err != nil {
					t.Error(err)
				}
			})
		})
	}
}

// postRaw is postJSON for an answer that has not the headers of each answer.
func (b *causeBrowser) postRaw(message string, header ...string) {
	w := b.request(http.MethodPost, message, append(header, "Content-Type", "application/json", "Accept", "application/json")...)
	b.answers = append(b.answers, strings.TrimSpace(w.Body.String()))
	b.heads = append(b.heads, fmt.Sprint(w.Code))
}

// take gives all that the browser got since the last call.
func (b *causeBrowser) take() string {
	var got []string
	for i, answer := range b.answers {
		got = append(got, strings.Fields(b.heads[i])[0]+" "+describe(answer))
	}
	b.answers, b.heads = nil, nil
	for _, page := range slices.Sorted(maps.Keys(b.sockets)) {
		for _, message := range b.sockets[page].take() {
			got = append(got, page+": "+describe(message))
		}
	}
	return strings.Join(got, "\n")
}

// faultCore makes the encoder of core panic for a page with this text, until the test ends.
func faultCore(t *testing.T, text string) {
	old := encodeCheck
	t.Cleanup(func() { encodeCheck = old })
	encodeCheck = func(c changes, cause send.Cause, number uint64, message []byte) {
		if bytes.Contains(message, []byte(text)) {
			panic("secret")
		}
		if old != nil {
			old(c, cause, number, message)
		}
	}
}

type faultState struct {
	N   int
	Bad bool
}

type faultApp struct{}

func (faultApp) Mount(s faultState, ctx *Context) (faultState, error) { return s, ctx.Subscribe("all") }

func (faultApp) Spoil(s faultState, _ *Context) (faultState, error) {
	return faultState{N: s.N + 1, Bad: true}, nil
}

func (faultApp) Repair(s faultState, _ *Context) (faultState, error) {
	return faultState{N: s.N + 1}, nil
}

// After a fault of core, the page still works, and the next answer has the full page.
func TestPanicOfOneMessage(t *testing.T) {
	logs := captureErrorLogs(t)
	faultCore(t, "the fault")
	handle := func(state faultState) LiveHandler {
		return Must(New("fault", WithParseText(`<p>{{.N}}</p>{{if .Bad}}the fault{{end}}`), WithOpenTopics())).Handle(faultApp{}, AsState(&state))
	}
	h := handle(faultState{})
	srv, broken := httptest.NewServer(h), httptest.NewServer(handle(faultState{Bad: true}))
	defer srv.Close()
	defer broken.Close()
	ask := askOverWebSocket(t, srv.URL)
	refusal := `{"tree":{},"meta":{"success":false,"errors":{"_general":"` + panicText + `"},"action":"spoil"},"answers":3}`
	wantFullPage := func(over, answer string) {
		t.Helper()
		if !strings.Contains(answer, `"s":["\u003cp`) || !strings.Contains(answer, `"success":true`) {
			t.Errorf("%s: the next action gets %s, want the full page", over, answer)
		}
	}
	if got := ask(`{"action":"spoil","n":3}`); got != refusal {
		t.Errorf("the browser gets %s, want %s", got, refusal)
	}
	wantFullPage("WebSocket", ask(`{"action":"repair","n":4}`))
	if err := h.Publish("all", "spoil", nil); err != nil {
		t.Fatal(err)
	}
	// The page can get a message of the browser before the push that waits.
	for end := time.Now().Add(5 * time.Second); strings.Count(logs.String(), "Recovered from a panic") < 2 && time.Now().Before(end); {
		time.Sleep(time.Millisecond)
	}
	wantFullPage("WebSocket, after a push", ask(`{"action":"repair","n":5}`))

	p := newPerson(t, srv.URL)
	p.post(srv.URL, "", `{"action":"repair"}`)
	resp := postUpload(t, srv.URL, "", `{"action":"spoil"}`, p.cookies)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusInternalServerError {
		t.Errorf("status %d, want 500", resp.StatusCode)
	}
	wantFullPage("HTTP", p.post(srv.URL, "", `{"action":"repair"}`))
	if ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(broken.URL, "http"), nil); err != nil {
		t.Error(err)
	} else if _, message, err := ws.ReadMessage(); err == nil {
		t.Errorf("a page with a fault gets %s, want the end of the connection", message)
	}
	if got := logs.String(); strings.Count(got, "Recovered from a panic") != 4 || strings.Count(got, "call=message") != 2 || strings.Count(got, "call=connection") != 1 || strings.Count(got, "level=ERROR") != 4 {
		t.Errorf("the log has %s", got)
	}
}

type rowsState struct {
	Text string
	Bad  bool
}

// Rows panics while the template runs. text/template makes no error of a panic in an
// iterator.
func (s rowsState) Rows() iter.Seq[string] {
	return func(yield func(string) bool) {
		if s.Bad {
			panic("secret")
		}
		yield(s.Text)
	}
}

type rowsApp struct{}

func (rowsApp) Load(s rowsState, ctx *Context) (rowsState, error) {
	Async(ctx, soon, func(s rowsState, _ string, _ error) (rowsState, error) {
		return rowsState{Text: "loaded"}, nil
	})
	return rowsState{Bad: true}, nil
}

func (rowsApp) Spoil(rowsState, *Context) (rowsState, error) { return rowsState{Bad: true}, nil }

// The page can have an error for a moment. So a panic of the template takes no other work
// with it, and is one line in the log.
func TestPanicOfTheTemplate(t *testing.T) {
	t.Chdir(t.TempDir()) // for .uploads
	logs := captureErrorLogs(t)
	srv := httptest.NewServer(Must(New("rows", append([]Option{WithParseText(`{{range .Rows}}<i>{{.}} {{$.lvt.Pending}}</i>{{end}}`)}, onlyPDF...)...)).Handle(rowsApp{}, AsState(&rowsState{})))
	defer srv.Close()
	ws := connectWS(t, "ws"+strings.TrimPrefix(srv.URL, "http"))
	frames := wsFrameReader(t, ws)
	ask := func(message string) string { sendText(t, ws, message); return waitFrame(t, frames) }

	if got := ask(`{"action":"load","n":3}`); !strings.Contains(got, pageErrorText) {
		t.Errorf("the action gets %s, want %q", got, pageErrorText)
	}
	if got := waitFrame(t, frames); !strings.Contains(got, "loaded") || !strings.Contains(got, "false") {
		t.Errorf("the browser gets %s, want the result of the Async", got)
	}
	ask(`{"action":"spoil","n":4}`)
	if got := ask(`{"action":"upload_start","upload_name":"scan","files":[{"name":"cat.png","type":"image/png","size":5}]}`); !strings.Contains(got, "cat.png") {
		t.Errorf("upload_start gets %s", got)
	}
	if got := waitFrame(t, frames); !strings.Contains(got, `"code":"render"`) {
		t.Errorf("after upload_start, the browser gets %s, want the error of the page", got)
	}
	if got := ask(`{"action":"load","n":5}`); !strings.Contains(got, `"answers":5`) {
		t.Errorf("upload_start gets a second answer: %s", got)
	}
	if got := logs.String(); strings.Contains(got, "Recovered from a panic") || strings.Count(got, "secret") != strings.Count(got, "level=ERROR") || !strings.Contains(got, "rowsState.Rows") {
		t.Errorf("the log has %s", got)
	}
}

// Only a joined error of panics is in the log already.
func TestIsPanic(t *testing.T) {
	other := errors.New("other")
	for _, c := range []struct {
		err  error
		want bool
	}{
		{nil, false}, {other, false}, {errPanicked, true}, {fmt.Errorf("in: %w", errPanicked), true},
		{errors.Join(errPanicked, errPanicked), true}, {errors.Join(errPanicked, other), false},
		{fmt.Errorf("in: %w", errors.Join(other, errPanicked)), false}, {fmt.Errorf("%w %w", errPanicked, other), false},
	} {
		if got := isPanic(c.err); got != c.want {
			t.Errorf("isPanic(%v) = %v", c.err, got)
		}
	}
}

type notFoundApp struct{}

func (notFoundApp) Load(s rowsState, ctx *Context) (rowsState, error) {
	Async(ctx, soon, func(s rowsState, _ string, _ error) (rowsState, error) {
		return s, fmt.Errorf("the archive: %w", ErrMethodNotFound)
	})
	return s, nil
}

// Core finds out alone that an action has no method. An ErrMethodNotFound that the app
// returns is an error like any other.
func TestAsyncErrorIsInTheLog(t *testing.T) {
	var logs syncBuf
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer slog.SetDefault(old)
	srv := httptest.NewServer(Must(New("async", WithParseText(`<i>{{.Text}}{{.lvt.Pending}}</i>`))).Handle(notFoundApp{}, AsState(&rowsState{})))
	defer srv.Close()
	ws := connectWS(t, "ws"+strings.TrimPrefix(srv.URL, "http"))
	frames := wsFrameReader(t, ws)
	sendText(t, ws, `{"action":"load","n":1}`)
	waitFrame(t, frames)
	waitFrame(t, frames)
	if !strings.Contains(logs.String(), "the archive") {
		t.Errorf("the log has %s", logs.String())
	}
}

type goexitApp struct{}

func (goexitApp) Load(s rowsState, ctx *Context) (rowsState, error) {
	Async(ctx, func(context.Context) (string, error) { runtime.Goexit(); return "", nil },
		func(s rowsState, _ string, err error) (rowsState, error) { return s, err })
	return s, nil
}

// runtime.Goexit, as in t.FailNow, ends the goroutine without a return and without a panic.
func TestLoadingEndsAfterGoexit(t *testing.T) {
	bubble(t, goexitApp{}, AsState(&rowsState{}), `<i>{{.lvt.Pending}}</i>{{.lvt.Error "_general"}}`, func(b *causeBrowser) {
		b.open("this")
		b.sockets["this"].take()
		b.app.forget()
		b.send("this", action("load"))
		b.gets("Loading", `{"0":"true"}`, `{"0":"false","1":"`+errPanicked.Error()+`"}`)
		if log := strings.Join(b.app.logged, "\n"); !strings.Contains(log, "Goexit") {
			t.Errorf("the log has %q", log)
		}
	})
}

type mainApp struct{}
type partApp struct{}

func (mainApp) Save(s rowsState, ctx *Context) (rowsState, error) {
	next, err := DispatchWithState(partApp{}, s, ctx)
	return next.(rowsState), err
}

// The error of DispatchWithState has the name of a type of the app. Only the log gets it.
func TestDispatchToAPartWithoutTheMethod(t *testing.T) {
	bubble(t, mainApp{}, AsState(&rowsState{}), `<i>{{.Text}}</i>`, func(b *causeBrowser) {
		b.open("this")
		b.sockets["this"].take()
		b.app.forget()
		b.send("this", action("save"))
		b.gets("the action", `{} error _general: `+unknownActionText)
		if log := strings.Join(b.app.logged, "\n"); !strings.Contains(log, "partApp") {
			t.Errorf("the log has %q", log)
		}
	})
}
