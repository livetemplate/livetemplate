package inspect

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/cdproto/security"
	"github.com/chromedp/chromedp"
	lt "github.com/livetemplate/livetemplate"
)

type payState struct{ Text string }

// payCtrl pays, and closes the connection of the browser in the middle if cuts is true.
type payCtrl struct {
	log  *requestLog
	cuts *atomic.Bool
}

type connOfRequest struct{}

func (c payCtrl) cut(ctx *lt.Context) {
	time.Sleep(300 * time.Millisecond)
	if c.cuts.Load() {
		_ = ctx.Request().Context().Value(connOfRequest{}).(net.Conn).Close()
	}
	time.Sleep(500 * time.Millisecond)
}

func (c payCtrl) Pay(s payState, ctx *lt.Context) (payState, error) {
	c.log.add("run")
	c.cut(ctx)
	s.Text = "paid " + ctx.GetString("id")
	return s, nil
}

func (c payCtrl) PayLater(s payState, ctx *lt.Context) (payState, error) {
	id := ctx.GetString("id")
	lt.Async(ctx, func(context.Context) (string, error) {
		c.log.add("run")
		c.cut(ctx)
		return "paid " + id, nil
	}, func(s payState, text string, err error) (payState, error) {
		s.Text = text
		return s, err
	})
	return s, nil
}

// smallClient does what the client of the release does for an action without a WebSocket.
const smallClient = `
let page = "", action = 0, shows = 0;
async function first() {
	const name = document.querySelector("[data-lvt-page]").dataset.lvtPage;
	page = (await (await fetch("/?lvt-page=" + name, {headers: {Accept: "application/json"}})).json()).page;
}
async function act(name, id, hasNumber) {
	const headers = {Accept: "application/json", "Content-Type": "application/json", "X-Lvt-Page": page};
	if (hasNumber) { headers["X-Lvt-N"] = String(++action); headers["X-Lvt-Shows"] = String(shows); }
	try {
		const answer = await fetch("/", {method: "POST", headers, body: JSON.stringify({action: name, data: {id}})});
		const message = await answer.json();
		shows = message.order;
		return JSON.stringify(message.tree);
	} catch (e) { return "no answer"; }
}`

// TestNoSecondRun: Chrome sends a request again by itself if its connection closes without an
// answer. With the number of the action, the method runs one time, and the page gets its result.
// Without the number, the action runs again, so the trial is a real one.
func TestNoSecondRun(t *testing.T) {
	for _, http2 := range []bool{false, true} {
		log, cuts := &requestLog{}, &atomic.Bool{}
		tmpl := lt.Must(lt.New("pay", lt.WithWebSocketDisabled(), lt.WithParseText(`<!DOCTYPE html><html><head><title>P</title><link rel="icon" href="data:,"></head><body><p>{{.Text}}</p><script>`+smallClient+`</script></body></html>`)))
		page := tmpl.Handle(payCtrl{log, cuts}, lt.AsState(&payState{}))
		start := func(limit time.Duration) (ctx context.Context) {
			ln, err := net.Listen("tcp", ":0")
			if err != nil {
				t.Fatal(err)
			}
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				log.add(r.Method + " " + r.Proto)
				page.ServeHTTP(w, r)
			}))
			_ = srv.Listener.Close()
			srv.Listener, srv.EnableHTTP2 = ln, http2
			srv.Config.WriteTimeout = limit
			srv.Config.ConnContext = func(ctx context.Context, c net.Conn) context.Context {
				return context.WithValue(ctx, connOfRequest{}, c)
			}
			scheme := "http"
			if http2 {
				scheme = "https"
				srv.StartTLS()
			} else {
				srv.Start()
			}
			t.Cleanup(srv.Close)
			ctx, _ = startTab(t, log.String)
			address := fmt.Sprintf("%s://host.docker.internal:%d/", scheme, ln.Addr().(*net.TCPAddr).Port)
			if err := chromedp.Run(ctx, security.SetIgnoreCertificateErrors(true), chromedp.Navigate(address)); err != nil {
				t.Fatal(err)
			}
			return ctx
		}
		for i, test := range []struct {
			name, action string
			cuts         bool
			limit        time.Duration
			hasNumber    bool
		}{
			{"the connection closes during the method", "pay", true, 0, true},
			{"the connection closes during the work of an Async", "payLater", true, 0, true},
			{"the WriteTimeout is shorter than the method", "pay", false, 400 * time.Millisecond, true},
			{"the connection closes, without the number", "pay", true, 0, false},
		} {
			t.Run(fmt.Sprint(test.name, " HTTP/2: ", http2), func(t *testing.T) {
				ctx := start(test.limit)
				cuts.Store(test.cuts)
				id := fmt.Sprint("bill-", i)
				before, asked := log.count("run"), log.count("POST")
				var got string
				if err := chromedp.Run(ctx, chromedp.Evaluate(fmt.Sprintf(`first().then(() => act(%q, %q, %v))`, test.action, id, test.hasNumber), &got,
					func(p *runtime.EvaluateParams) *runtime.EvaluateParams { return p.WithAwaitPromise(true) })); err != nil {
					t.Fatal(err)
				}
				time.Sleep(time.Second) // for a run that comes late
				runs, requests := log.count("run")-before, log.count("POST")-asked
				t.Logf("%d requests, %d runs, the page has %s", requests, runs, got)
				if (requests > 1) != test.cuts {
					t.Errorf("Chrome sent the action %d times", requests)
				}
				if !test.hasNumber {
					if runs < 2 {
						t.Errorf("without the number, the method ran %d times. Does Chrome still repeat a request?", runs)
					}
					return
				}
				if runs != 1 || !strings.Contains(got, "paid "+id) {
					t.Errorf("the method ran %d times, and the page has %s", runs, got)
				}
				if want := map[bool]string{false: "POST HTTP/1.1", true: "POST HTTP/2.0"}[http2]; log.count(want) == 0 {
					t.Errorf("no request with %s:\n%s", want, log)
				}
			})
		}
	}
}
