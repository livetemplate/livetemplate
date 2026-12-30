package livetemplate

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

type numberState struct {
	Text  string `lvt:"persist,sync"`
	Count int
	Fail  bool
}

func (s numberState) Bad() (string, error) {
	if s.Fail {
		return "", errors.New("render")
	}
	return "", nil
}

const numberPage = `<p>{{.Text}}</p><i>{{.Count}}</i>{{.Bad}}`

type numberController struct {
	release  chan struct{} // lets the Async work end
	sessions chan Session
}

func (c *numberController) Mount(s numberState, ctx *Context) (numberState, error) {
	if q := ctx.GetString("q"); q != "" {
		s.Text = q
		if err := ctx.Session().TriggerAction("bump", nil); err != nil {
			return s, err
		}
	}
	return s, ctx.Subscribe(ctx.SelfTopic())
}

func (c *numberController) Save(s numberState, ctx *Context) (numberState, error) {
	s.Text = ctx.GetString("text")
	return s, nil
}

func (c *numberController) Same(s numberState, _ *Context) (numberState, error) { return s, nil }

func (c *numberController) Refuse(s numberState, _ *Context) (numberState, error) {
	return s, errors.New("no")
}

func (c *numberController) Break(s numberState, _ *Context) (numberState, error) {
	s.Fail = true
	return s, nil
}

func (c *numberController) Late(s numberState, ctx *Context) (numberState, error) {
	Async(ctx, func(context.Context) (string, error) { <-c.release; return "late", nil },
		func(s numberState, r string, err error) (numberState, error) { s.Text = r; return s, err })
	return s, nil
}

func (c *numberController) Tell(s numberState, ctx *Context) (numberState, error) {
	return s, ctx.Publish(ctx.SelfTopic(), "bump", nil)
}

func (c *numberController) Trigger(s numberState, ctx *Context) (numberState, error) {
	return s, ctx.Session().TriggerAction("bump", nil)
}

func (c *numberController) Chain(s numberState, ctx *Context) (numberState, error) {
	return s, ctx.Session().TriggerAction("trigger", nil)
}

// Keep gives its session to the test, as an action does that starts a goroutine.
func (c *numberController) Keep(s numberState, ctx *Context) (numberState, error) {
	c.sessions <- ctx.Session()
	return s, nil
}

func (c *numberController) Bump(s numberState, _ *Context) (numberState, error) {
	s.Count++
	return s, nil
}

func (c *numberController) Flow(s numberState, ctx *Context) (numberState, error) {
	Stream(ctx, "f", func(context.Context) (<-chan int, error) {
		events := make(chan int, 1)
		events <- 1
		return events, nil
	}, func(s numberState, _ int) (numberState, error) { s.Count += 100; return s, nil })
	return s, nil
}

func (c *numberController) UploadScanComplete(s numberState, ctx *Context) (numberState, error) {
	s.Text = "arrived"
	c.sessions <- ctx.Session()
	return s, ctx.Session().TriggerAction("bump", nil)
}

// summary shows the number of a message, and to which kind of message it belongs.
func summary(message map[string]any) string {
	n := "no number"
	if answers, ok := message["answers"]; ok {
		n = fmt.Sprint(answers)
	}
	meta, reply := message["meta"].(map[string]any)
	if !reply {
		return n
	}
	return fmt.Sprintf("%s, %v success=%v", n, meta["action"], meta["success"])
}

func TestActionNumber(t *testing.T) {
	t.Parallel()
	c := &numberController{release: make(chan struct{}, 1), sessions: make(chan Session, 1)}
	open := func(t *testing.T, opts ...Option) (a, b *tab) {
		srv, _, _ := setupTopicServerH(t, c, AsState(&numberState{}), numberPage, append([]Option{WithAuthenticator(headerGroupAuth{})}, opts...)...)
		a, b = openTab(t, srv, "/", "g"), openTab(t, srv, "/", "g")
		if got := summary(a.first); got != "no number, <nil> success=true" {
			t.Errorf("the first tree has %s", got)
		}
		return a, b
	}
	check := func(t *testing.T, tb *tab, what string, want ...string) {
		t.Helper()
		for _, want := range want {
			if got := summary(tb.next(t, what)); got != want {
				t.Errorf("%s: got %q, want %q", what, got, want)
			}
		}
	}

	for _, test := range []struct {
		name, message string
		own, peer     []string // the messages for the tab of the action, and for another tab
	}{
		{"a reply", `{"action":"same","data":{"n":"3"},"n":7}`, []string{"7, same success=true"}, nil},
		{"a client without numbers", `{"action":"same"}`, []string{"no number, same success=true"}, nil},
		{"a large number", `{"action":"same","n":9007199254740991}`, []string{"9.007199254740991e+15, same success=true"}, nil},
		{"an error of the action", `{"action":"refuse","n":7}`, []string{"7, refuse success=false"}, nil},
		{"an unknown action", `{"action":"nothing","n":7}`, []string{"7, nothing success=false"}, nil},
		{"a template error", `{"action":"break","n":7}`, []string{"7, break success=false"}, nil},
		{"a link", `{"action":"__navigate__","data":{"q":"x"},"n":7}`, []string{"7, __navigate__ success=true", "7"}, []string{"no number", "no number"}},
		{"a ping", `{"action":"__ping__","n":7}`, []string{"no number"}, nil},
		{"the full page", `{"action":"__full__","n":7}`, []string{"no number, __full__ success=true"}, nil},
		{"a change that another tab follows", `{"action":"save","data":{"text":"a"},"n":7}`, []string{"7, save success=true"}, []string{"no number"}},
		{"Publish", `{"action":"tell","n":7}`, []string{"7, tell success=true"}, []string{"no number"}},
		{"TriggerAction", `{"action":"trigger","n":7}`, []string{"7, trigger success=true", "7"}, []string{"no number"}},
		{"TriggerAction of a triggered action", `{"action":"chain","n":7}`, []string{"7, chain success=true", "7", "no number"}, nil},
		{"a stream", `{"action":"flow","n":7}`, []string{"7, flow success=true", "7"}, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			a, b := open(t)
			sendText(t, a.ws, test.message)
			check(t, a, "the own tab", test.own...)
			if test.name == "TriggerAction of a triggered action" {
				return // each tab triggers, so the tabs get more updates
			}
			check(t, b, "the other tab", test.peer...)
			a.expectNothing(t, "the own tab")
		})
	}

	t.Run("an Async result after the next action", func(t *testing.T) {
		a, _ := open(t)
		sendText(t, a.ws, `{"action":"late","n":7}`)
		check(t, a, "the reply", "7, late success=true")
		sendText(t, a.ws, `{"action":"same","n":8}`)
		check(t, a, "the next reply", "8, same success=true")
		c.release <- struct{}{}
		check(t, a, "the result", "7")
	})

	t.Run("a goroutine that calls after the action", func(t *testing.T) {
		a, _ := open(t)
		sendText(t, a.ws, `{"action":"keep","n":7}`)
		kept := <-c.sessions
		check(t, a, "the reply", "7, keep success=true")
		if err := kept.TriggerAction("bump", nil); err != nil {
			t.Fatal(err)
		}
		check(t, a, "the push", "no number")
	})

	t.Run("the rate limit", func(t *testing.T) {
		a, _ := open(t, WithMessageRateLimit(0.001, 1))
		sendText(t, a.ws, `{"action":"same","n":7}`)
		check(t, a, "the first action", "7, same success=true")
		sendText(t, a.ws, `{"action":"same","data":{"action":"__full__","n":3,"text":"`+strings.Repeat("a", 100)+`"},"n":8}`)
		check(t, a, "the refusal", "8, <nil> success=false")
		sendText(t, a.ws, `{"action":"__full__"}`)
		check(t, a, "the refusal of a full page", "no number, __full__ success=false")
	})

	t.Run("HTTP", func(t *testing.T) {
		_, _, h := setupTopicServerH(t, c, AsState(&numberState{}), numberPage, WithAuthenticator(headerGroupAuth{}))
		r := stepRequest(0)
		r.Body = io.NopCloser(strings.NewReader(`{"action":"save","data":{"text":"a"},"n":7}`))
		if got := summary(answer(t, h, r)); got != "no number, save success=true" {
			t.Errorf("the answer has %s", got)
		}
		get := stepRequest(0)
		get.Method = http.MethodGet
		if got := summary(answer(t, h, get)); got != "no number, <nil> success=true" {
			t.Errorf("the page has %s", got)
		}
	})
}

// TestActionNumberOfAnUpload: the end of an upload is an action of the app, and
// also has a reply when a file did not arrive.
func TestActionNumberOfAnUpload(t *testing.T) {
	dir := t.TempDir()
	c := &numberController{sessions: make(chan Session, 1)}
	srv, _, _ := setupTopicServerH(t, c, AsState(&numberState{}), numberPage,
		WithAuthenticator(&fixedGroupAuth{groupID: "upload"}), WithUpload("scan", UploadConfig{Mode: UploadModeVolume, Dir: dir}))
	u := connectUploader(t, "ws"+strings.TrimPrefix(srv.URL, "http"), dir)
	complete := func(id string, n int) {
		u.send(map[string]any{"action": "upload_complete", "upload_name": "scan", "entry_ids": []string{id}, "n": n})
	}
	expect := func(end string) {
		t.Helper()
		if got := string(u.wait(`"tree"`)); !strings.HasSuffix(got, end) {
			t.Errorf("got %s, want a message that ends with %s", got, end)
		}
	}
	id := u.start(3)[0]
	u.chunk(id, 3)
	complete(id, 7)
	expect(`"meta":{"success":true,"errors":{},"action":"upload_scan_complete"},"answers":7}`)
	expect(`{"tree":{"1":"1"},"answers":7}`)
	if err := (<-c.sessions).TriggerAction("bump", nil); err != nil {
		t.Fatal(err)
	}
	expect(`{"tree":{"1":"2"}}`)
	complete("no such file", 8)
	expect(`"action":"upload_scan_complete"},"answers":8}`)
}
