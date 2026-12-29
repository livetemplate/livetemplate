package livetemplate

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

type lateState struct{ Heard string }

type lateController struct {
	entered, release chan struct{}
	triggered        chan error
	worked           chan struct{} // the late Async or Stream ran
	left             chan struct{} // a connection ended
}

func (c *lateController) OnDisconnect() {
	select {
	case c.left <- struct{}{}:
	default:
	}
}

func (c *lateController) Mount(s lateState, ctx *Context) (lateState, error) {
	return s, ctx.Subscribe(ctx.SelfTopic())
}

func (c *lateController) Slow(s lateState, ctx *Context) (lateState, error) {
	session := ctx.Session()
	c.entered <- struct{}{}
	<-c.release
	c.triggered <- session.TriggerAction("hear", map[string]interface{}{"w": "late-trigger"})
	Async(ctx, func(context.Context) (string, error) {
		c.worked <- struct{}{}
		return "", nil
	}, func(s lateState, _ string, err error) (lateState, error) { return s, err })
	Stream(ctx, "late", func(context.Context) (<-chan int, error) {
		c.worked <- struct{}{}
		return nil, errors.New("not needed")
	}, func(s lateState, _ int) (lateState, error) { return s, nil })
	Changed(ctx, "late-news") // it has no data of the session, so it stays
	ctx.SetFlash("success", "late-flash")
	if err := ctx.Publish(ctx.SelfTopic(), "Hear", map[string]interface{}{"w": "late-publish"}); err != nil {
		return s, err
	}
	return s, ctx.Redirect("/", http.StatusSeeOther)
}

func (c *lateController) Hear(s lateState, ctx *Context) (lateState, error) {
	s.Heard = ctx.GetString("w")
	return s, nil
}

func (c *lateController) Noop(s lateState, _ *Context) (lateState, error) { return s, nil }

func (c *lateController) Out(s lateState, ctx *Context) (lateState, error) {
	if err := ctx.EndSession(); err != nil {
		return s, err
	}
	ctx.SetFlash("success", "signed-out")
	return lateState{}, ctx.Redirect("/", http.StatusSeeOther)
}

// A slow action that ends after the sign-out sends nothing to the session, over a socket
// and over HTTP. The sign-out keeps its own flash and drops one from before.
func TestEndSession_LateNews(t *testing.T) {
	for _, over := range []string{"socket", "http"} {
		t.Run(over, func(t *testing.T) {
			c := &lateController{entered: make(chan struct{}), release: make(chan struct{}),
				triggered: make(chan error, 1), worked: make(chan struct{}, 4), left: make(chan struct{}, 4)}
			srv, _, h := setupTopicServerH(t, c, AsState(&lateState{}),
				`<p>{{.Heard}}|{{.lvt.Flash "success"}}</p>`, WithAuthenticator(headerGroupAuth{}))
			useOwnProcess(t, h.(*liveHandler))

			post := func(p *browserPage, action, cookie string) string {
				header := http.Header{"Content-Type": {"application/x-www-form-urlencoded"}, "Accept": {"application/json"}}
				if cookie != "" {
					header.Set("Cookie", cookie)
				}
				res, _ := p.do(t, http.MethodPost, "/", strings.NewReader(url.Values{"lvt-action": {action}}.Encode()), header)
				if res == nil {
					return ""
				}
				return strings.Join(res.Header["Set-Cookie"], "; ")
			}

			first := loadPageOf(t, srv, "/", "g1")
			slow := make(chan string, 1)
			if over == "socket" {
				first.connect(t, "/").send(t, "slow", nil)
			} else {
				go func() { slow <- post(loadPageOf(t, srv, "/", "g1"), "slow", "") }()
			}
			<-c.entered
			cookies := post(first, "out", "lvt-flash=success%3Dold-flash")
			if strings.Contains(cookies, "old-flash") || !strings.Contains(cookies, "signed-out") {
				t.Errorf("the flash of the sign-out: %s", cookies)
			}

			next := loadPageOf(t, srv, "/", "g1").connect(t, "/")
			close(c.release)
			if err := <-c.triggered; err == nil {
				t.Error("TriggerAction of the ended session gave no error")
			}
			if over == "http" {
				if got := <-slow; strings.Contains(got, "late-flash") {
					t.Error("the late action set a flash cookie: ", got)
				}
			}
			if over == "socket" {
				<-c.left // the slow action is over, with its publish and the start of its work
			}
			next.send(t, "noop", nil)
			if got := next.until(t, "success"); strings.Contains(got, "late-") {
				t.Error("the next person got late news: ", got)
			}
			select {
			case <-c.worked:
				t.Error("an Async or a Stream of the late action ran")
			case <-time.After(200 * time.Millisecond): // a work that was started runs in this time
			}
		})
	}
}
