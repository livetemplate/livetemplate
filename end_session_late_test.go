package livetemplate

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/livetemplate/livetemplate/pubsub"
	"github.com/redis/go-redis/v9"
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
	if !ctx.IsHTTP() {
		return s, nil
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
	t.Parallel()
	for _, over := range []string{"socket", "http"} {
		t.Run(over, func(t *testing.T) {
			c := &lateController{entered: make(chan struct{}), release: make(chan struct{}),
				triggered: make(chan error, 1), worked: make(chan struct{}, 4), left: make(chan struct{}, 4)}
			srv, _, _ := setupTopicServerH(t, c, AsState(&lateState{}),
				`<p>{{.Heard}}|{{.lvt.Flash "success"}}</p>`, inOwnProcess(t), WithAuthenticator(headerGroupAuth{}))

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

// annDevices is one user whose devices each have a session of their own.
type annDevices struct{ headerGroupAuth }

func (annDevices) Identify(*http.Request) (string, error) { return "ann", nil }

// A slow action ends after its session. The other devices of the same user still get its news,
// because their sessions go on.
func TestEndSession_LateNewsForAnotherDevice(t *testing.T) {
	for count := 1; count <= 2; count++ {
		t.Run(fmt.Sprint(count, " servers"), func(t *testing.T) {
			c := &lateController{entered: make(chan struct{}), release: make(chan struct{}),
				triggered: make(chan error, 1), worked: make(chan struct{}, 4), left: make(chan struct{}, 4)}
			var s []*httptest.Server
			var h []*liveHandler
			_, mr := newRedisStore(t)
			for range count {
				client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
				t.Cleanup(func() { _ = client.Close() })
				srv, _, handler := setupTopicServerH(t, c, AsState(&lateState{}), `<p>{{.Heard}}</p>`,
					WithAuthenticator(annDevices{}), WithSessionStore(redisStoreWith(t, client)), WithPubSubBroadcaster(pubsub.NewRedisBroadcaster(client)))
				(&process{}).add(handler.(*liveHandler))
				s, h = append(s, srv), append(h, handler.(*liveHandler))
			}
			first := loadPageOf(t, s[0], "/", "g1")
			old := first.connect(t, "/")
			key := sessionKey(strings.TrimPrefix(browserOf(t, "g1").cookie, plainSessionCookie+"="))
			browserOf(t, "g2").cookie = plainSessionCookie + "=of-last-week" // else it is a first tab too, see isRaced
			device := loadPageOf(t, s[count-1], "/", "g2").connect(t, "/")
			old.send(t, "slow", nil)
			receive(t, "the slow action", c.entered)
			if res, _ := first.do(t, http.MethodPost, "/", strings.NewReader("lvt-action=out"), http.Header{"Content-Type": {"application/x-www-form-urlencoded"}, pageHeader: {first.token}}); res == nil || res.StatusCode != http.StatusSeeOther {
				t.Fatal("no sign-out: ", res)
			}
			waitFor(t, "the end of the session", func() bool { return h[0].process.isOver(key) })
			close(c.release)
			if err := receive(t, "TriggerAction", c.triggered); err == nil {
				t.Error("TriggerAction of the ended session gave no error")
			}
			device.until(t, "late-publish")
			device.wantOpen(t, "the other device")
		})
	}
}
