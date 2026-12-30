package livetemplate

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unsafe"
)

type resetState struct {
	Text string `lvt:"persist,sync"`
	Fail bool
}

func (s resetState) Bad() (string, error) {
	if s.Fail {
		return "", errors.New("render")
	}
	return "", nil
}

type resetController struct {
	events chan string // for the stream of Mount
}

func (c *resetController) Mount(s resetState, ctx *Context) (resetState, error) {
	ctx.ResetField("mount")
	if q := ctx.GetString("q"); q != "" {
		s.Text = q
	}
	Stream(ctx, "mount", func(context.Context) (<-chan string, error) { return c.events, nil }, resetFromStream(ctx))
	return s, ctx.Subscribe(ctx.SelfTopic())
}

func (c *resetController) OnConnect(s resetState, ctx *Context) (resetState, error) {
	ctx.ResetField("connect")
	return s, nil
}

// resetFromStream resets the field that an event names.
func resetFromStream(ctx *Context) func(resetState, string) (resetState, error) {
	return func(s resetState, field string) (resetState, error) {
		if field == "none" {
			return s, nil
		}
		ctx.ResetField(field)
		return s, nil
	}
}

func (c *resetController) Same(s resetState, _ *Context) (resetState, error) { return s, nil }

func (c *resetController) Reset(s resetState, ctx *Context) (resetState, error) {
	ctx.ResetField("note", "dialog")
	return s, nil
}

func (c *resetController) NoNames(s resetState, ctx *Context) (resetState, error) {
	ctx.ResetField()
	return s, nil
}

func (c *resetController) Save(s resetState, ctx *Context) (resetState, error) {
	s.Text = ctx.GetString("text")
	ctx.ResetField("note")
	return s, nil
}

func (c *resetController) Refuse(s resetState, ctx *Context) (resetState, error) {
	ctx.ResetField("password")
	return s, errors.New("no")
}

func (c *resetController) Break(s resetState, ctx *Context) (resetState, error) {
	ctx.ResetField("note")
	s.Fail = true
	return s, nil
}

func (c *resetController) Repair(s resetState, _ *Context) (resetState, error) {
	s.Fail = false
	return s, nil
}

func (c *resetController) Copy(s resetState, ctx *Context) (resetState, error) {
	ctx.ResetField("before")
	ctx.WithUserID("other").ResetField("copy")
	return s, nil
}

func (c *resetController) Late(s resetState, ctx *Context) (resetState, error) {
	ctx.ResetField("now")
	work := func(context.Context) (string, error) { return "", nil }
	Async(ctx, work, func(s resetState, _ string, _ error) (resetState, error) {
		ctx.ResetField("late")
		return s, errors.New("no") // the names go out also after an error
	})
	return s, nil
}

func (c *resetController) Flow(s resetState, ctx *Context) (resetState, error) {
	Stream(ctx, "flow", func(context.Context) (<-chan string, error) {
		events := make(chan string, 2)
		events <- "event"
		events <- "none"
		return events, nil
	}, resetFromStream(ctx))
	return s, nil
}

func (c *resetController) Publish(s resetState, ctx *Context) (resetState, error) {
	return s, ctx.Publish(ctx.SelfTopic(), ctx.GetString("action"), nil)
}

func (c *resetController) Trigger(s resetState, ctx *Context) (resetState, error) {
	return s, ctx.Session().TriggerAction("reset", nil)
}

func (c *resetController) UploadScanComplete(s resetState, ctx *Context) (resetState, error) {
	ctx.ResetField("scan")
	return s, errors.New("no")
}

// resetSummary shows the names of a message after its number and its kind.
func resetSummary(message map[string]any) string {
	if reset, ok := message["reset"]; ok {
		return fmt.Sprintf("%s, reset %v", summary(message), reset)
	}
	return summary(message)
}

const resetPage = `<p>{{.Text}}</p>{{.Bad}}`

// TestResetField shows which updates have the names of Context.ResetField. Mount
// and OnConnect call it too, and no update has their names.
func TestResetField(t *testing.T) {
	quietLogs(t)
	open := func(t *testing.T, c *resetController) (a, b *tab, h LiveHandler) {
		srv, _, h := setupTopicServerH(t, c, AsState(&resetState{}), resetPage, WithAuthenticator(headerGroupAuth{}))
		a, b = openTab(t, srv, "/", "g"), openTab(t, srv, "/", "g")
		if got := resetSummary(a.first); got != "no number, <nil> success=true" {
			t.Errorf("the first tree has %s", got)
		}
		return a, b, h
	}
	check := func(t *testing.T, tb *tab, what string, want ...string) {
		t.Helper()
		for _, want := range want {
			if got := resetSummary(tb.next(t, what)); got != want {
				t.Errorf("%s: got %q, want %q", what, got, want)
			}
		}
		tb.expectNothing(t, what)
	}

	for _, test := range []struct {
		name, message string
		own, peer     []string // the messages for the tab of the action, and for another tab
	}{
		{"a reply", `{"action":"reset","n":7}`, []string{"7, reset success=true, reset [note dialog]"}, nil},
		{"no names", `{"action":"noNames","n":7}`, []string{"7, noNames success=true"}, nil},
		{"a copy of the context", `{"action":"copy","n":7}`, []string{"7, copy success=true, reset [before copy]"}, nil},
		{"an error of the action", `{"action":"refuse","n":7}`, []string{"7, refuse success=false, reset [password]"}, nil},
		{"an Async result", `{"action":"late","n":7}`, []string{"7, late success=true, reset [now]", "7, reset [late]"}, nil},
		{"a stream, and its next event", `{"action":"flow","n":7}`, []string{"7, flow success=true", "7, reset [event]", "7"}, nil},
		{"Publish", `{"action":"publish","data":{"action":"reset"},"n":7}`, []string{"7, publish success=true"}, []string{"no number, reset [note dialog]"}},
		{"Publish of an action with an error", `{"action":"publish","data":{"action":"refuse"},"n":7}`, []string{"7, publish success=true"}, nil},
		{"TriggerAction", `{"action":"trigger","n":7}`, []string{"7, trigger success=true", "7, reset [note dialog]"}, []string{"no number, reset [note dialog]"}},
		{"a change that another tab follows", `{"action":"save","data":{"text":"a"},"n":7}`, []string{"7, save success=true, reset [note]"}, []string{"no number"}},
		{"a link", `{"action":"__navigate__","data":{"q":"x"},"n":7}`, []string{"7, __navigate__ success=true"}, []string{"no number"}},
		{"the full page", `{"action":"__full__"}`, []string{"no number, __full__ success=true"}, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			a, b, _ := open(t, &resetController{})
			sendText(t, a.ws, test.message)
			check(t, a, "the own tab", test.own...)
			check(t, b, "the other tab", test.peer...)
		})
	}

	t.Run("a template error drops the names", func(t *testing.T) {
		t.Parallel()
		a, _, _ := open(t, &resetController{})
		sendText(t, a.ws, `{"action":"break","n":7}`)
		sendText(t, a.ws, `{"action":"repair","n":8}`)
		check(t, a, "the refusal and the next reply", "7, break success=false", "8, repair success=true")
	})

	t.Run("Remount", func(t *testing.T) {
		t.Parallel()
		a, _, h := open(t, &resetController{})
		if err := h.Remount(sessionTopic("g")); err != nil {
			t.Fatal(err)
		}
		check(t, a, "the update", "no number")
	})

	t.Run("a stream of Mount", func(t *testing.T) {
		t.Parallel()
		c := &resetController{events: make(chan string)}
		srv, _, _ := setupTopicServerH(t, c, AsState(&resetState{}), resetPage, WithAuthenticator(headerGroupAuth{}))
		a := openTab(t, srv, "/", "g")
		c.events <- "none"
		c.events <- "event"
		c.events <- "none"
		check(t, a, "the events", "no number", "no number, reset [event]", "no number")
	})
}

func TestResetFieldOverHTTP(t *testing.T) {
	quietLogs(t)
	_, _, h := setupTopicServerH(t, &resetController{}, AsState(&resetState{}), resetPage, WithAuthenticator(headerGroupAuth{}))
	for _, test := range []struct{ message, want string }{
		{`{"action":"reset"}`, "no number, reset success=true, reset [note dialog]"},
		{`{"action":"refuse"}`, "no number, refuse success=false, reset [password]"},
		{`{"action":"same"}`, "no number, same success=true"},
	} {
		r := stepRequest(0)
		r.Body = io.NopCloser(strings.NewReader(test.message))
		if got := resetSummary(answer(t, h, r)); got != test.want {
			t.Errorf("%s: got %q, want %q", test.message, got, test.want)
		}
	}

	get := stepRequest(0)
	get.Method = http.MethodGet
	if got := resetSummary(answer(t, h, get)); got != "no number, <nil> success=true" {
		t.Errorf("the first tree has %s", got)
	}

	form := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("reset="))
	form.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	form.Header.Set("X-Group", "http")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, form)
	if w.Code != http.StatusSeeOther || w.Body.Len() != 0 {
		t.Errorf("a form without JavaScript got status %d and the body %q", w.Code, w.Body)
	}
}

func TestResetFieldOfAnUpload(t *testing.T) {
	quietLogs(t)
	dir := t.TempDir()
	srv, _, _ := setupTopicServerH(t, &resetController{}, AsState(&resetState{}), resetPage,
		WithAuthenticator(&fixedGroupAuth{groupID: "upload"}), WithUpload("scan", UploadConfig{Mode: UploadModeVolume, Dir: dir}))
	u := connectUploader(t, "ws"+strings.TrimPrefix(srv.URL, "http"), dir)
	id := u.start(3)[0]
	u.chunk(id, 3)
	u.send(map[string]any{"action": "upload_complete", "upload_name": "scan", "entry_ids": []string{id}, "n": 7})
	if got, end := string(u.wait(`"upload_scan_complete"`)), `"answers":7,"reset":["scan"]}`; !strings.HasSuffix(got, end) {
		t.Errorf("got %s, want a message that ends with %s", got, end)
	}
}

func TestResetFieldInMountWarns(t *testing.T) {
	logs := quietLogs(t)
	ctx := NewContext(context.Background(), "", nil)
	if _, err := callMount(&severalResets{}, resetState{}, ctx); err != nil {
		t.Fatal(err)
	}
	if got := ownLogs(logs.String()); strings.Count(got, "level=WARN") != 1 || !strings.Contains(got, "ResetField() calls in Mount are ignored") || !strings.Contains(got, `names="[a b c]"`) {
		t.Errorf("want one warning with the names, got %q", got)
	}
	if left := ctx.fieldResets().take(); left != nil {
		t.Errorf("the names %v stay for an update", left)
	}
}

// Each With*() copies the Context, and an action makes about nine copies. The
// next size of the allocator of Go is 320 bytes, so one more field of 8 bytes
// costs each action of each app about 290 bytes.
func TestContextStaysSmall(t *testing.T) {
	if size := unsafe.Sizeof(Context{}); size > 288 {
		t.Errorf("Context has %d bytes, want at most 288: put a field that all copies share into contextShared", size)
	}
}

func TestResetFieldWithoutNewContext(t *testing.T) {
	ctx := &Context{}
	ctx.ResetField("note")
	Async(ctx, func(context.Context) (int, error) { return 0, nil }, func(s resetState, _ int, _ error) (resetState, error) { return s, nil })
	Stream(ctx, "feed", func(context.Context) (<-chan string, error) { return nil, nil }, resetFromStream(ctx))
	if names := ctx.fieldResets().take(); names != nil {
		t.Errorf("got the names %v", names)
	}
}

type severalResets struct{}

func (*severalResets) Mount(s resetState, ctx *Context) (resetState, error) {
	ctx.ResetField("a", "b")
	ctx.ResetField("c")
	return s, nil
}

// quietLogs keeps the logs of a test out of the output, and returns them.
func quietLogs(t *testing.T) *syncBuf {
	t.Helper()
	old := slog.Default()
	t.Cleanup(func() { slog.SetDefault(old) })
	logs := new(syncBuf)
	slog.SetDefault(slog.New(slog.NewTextHandler(logs, nil)))
	return logs
}
