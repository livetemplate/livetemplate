package inspect

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/security"
	"github.com/chromedp/chromedp"
	lt "github.com/livetemplate/livetemplate"
)

type reportState struct{ Name, Report string }

// reportCtrl needs one second for its report.
type reportCtrl struct{ log *requestLog }

func (c reportCtrl) Mount(s reportState, ctx *lt.Context) (reportState, error) {
	s.Name, s.Report = ctx.GetString("name"), ""
	if ctx.ConnectRequest().URL.Path == "/" {
		s.Report = "nothing to load"
		return s, nil
	}
	name := s.Name
	lt.Async(ctx, func(ctx context.Context) (string, error) {
		c.log.add("work")
		select {
		case <-time.After(time.Second):
		case <-ctx.Done():
		}
		return "report of " + name, ctx.Err()
	}, func(s reportState, report string, err error) (reportState, error) {
		s.Report = report
		return s, err
	})
	return s, nil
}

func (reportCtrl) Say(s reportState, _ *lt.Context) (reportState, error) {
	s.Name = "said"
	return s, nil
}

type requestLog struct {
	mu    sync.Mutex
	lines []string
}

func (l *requestLog) add(line string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, line)
}

func (l *requestLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.lines, "\n")
}

func (l *requestLog) count(prefix string) (n int) {
	for line := range strings.Lines(l.String()) {
		if strings.HasPrefix(line, prefix) {
			n++
		}
	}
	return n
}

// TestSlowPage: the browser shows a page at once while the work of Mount runs, and the result
// comes later, each time from only one run of the work.
func TestSlowPage(t *testing.T) {
	bundle := clientBundle(t)
	if bundle == nil {
		t.Skip("the released client does not name its page in the request of a link")
	}
	// start opens a tab. The server has TLS, because Chrome sends Sec-Fetch-Dest only to such an address.
	start := func(t *testing.T, plain bool, opts ...lt.Option) (ctx context.Context, base string, log *requestLog) {
		log = &requestLog{}
		tmpl := lt.Must(lt.New("report", append(opts, lt.WithParseText(`<!DOCTYPE html><html><head><title>R</title></head><body>
<p>{{.Name}}: {{if .lvt.Pending}}Loading{{else}}{{.Report}}{{end}}</p><a href="/slow?name=link">slow</a><form method="post"><button name="say">Say</button></form><script src="/client.js"></script></body></html>`))...))
		page := tmpl.Handle(reportCtrl{log}, lt.AsState(&reportState{}))
		mux := http.NewServeMux()
		serveClient(mux, bundle)
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			switch query, isAsked := strings.CutSuffix(r.URL.RawQuery, "&lvt-wait=1"); {
			case r.URL.Path == "/frame":
				_, _ = fmt.Fprint(w, `<!DOCTYPE html><iframe sandbox src="/slow?name=f"></iframe>`)
				return
			case r.URL.Path == "/canonical" && isAsked: // one address for each page
				http.Redirect(w, r, "/canonical?"+query, http.StatusMovedPermanently)
				return
			case r.URL.Path != "/" && r.URL.Path != "/slow" && r.URL.Path != "/canonical":
				http.NotFound(w, r)
				return
			}
			kind := "page"
			if r.Method == http.MethodHead {
				kind = "head"
			} else if lt.WSIsUpgrade(r) {
				kind = "socket"
			} else if strings.HasPrefix(r.Header.Get("Accept"), "application/json") {
				kind = "json"
				defer log.add("end of json")
			}
			log.add(fmt.Sprintf("%s %s %s dest=%q purpose=%q", kind, r.Method, r.RequestURI, r.Header.Get("Sec-Fetch-Dest"), r.Header.Get("Sec-Purpose")))
			w.Header().Set("Content-Security-Policy", "default-src 'self'; connect-src *; style-src 'self' 'unsafe-inline'")
			page.ServeHTTP(w, r)
		})
		ln, err := net.Listen("tcp", ":0")
		if err != nil {
			t.Fatal(err)
		}
		srv := httptest.NewUnstartedServer(mux)
		_ = srv.Listener.Close()
		srv.Listener = ln
		scheme := "https"
		if plain {
			scheme = "http"
			srv.Start()
		} else {
			srv.StartTLS()
		}
		t.Cleanup(srv.Close)
		ctx, _ = startTab(t, log.String)
		if err := chromedp.Run(ctx, security.SetIgnoreCertificateErrors(true)); err != nil {
			t.Fatal(err)
		}
		return ctx, fmt.Sprintf("%s://host.docker.internal:%d", scheme, ln.Addr().(*net.TCPAddr).Port), log
	}
	open := func(t *testing.T, ctx context.Context, address string) {
		t.Helper()
		if err := chromedp.Run(ctx, chromedp.Navigate(address)); err != nil {
			t.Fatal(err)
		}
	}
	says := func(text string) string {
		return `document.querySelector("p")?.textContent.trim()===` + quote(text)
	}
	works := func(t *testing.T, log *requestLog, want int) {
		t.Helper()
		time.Sleep(300 * time.Millisecond)
		if n := log.count("work"); n != want {
			t.Errorf("the work ran %d times, want %d:\n%s", n, want, log)
		}
	}
	quickPage := func(t *testing.T, ctx context.Context) {
		t.Helper()
		var ms float64
		if err := chromedp.Run(ctx, chromedp.Evaluate(`(e=>e.responseEnd-e.requestStart)(performance.getEntriesByType("navigation")[0])`, &ms)); err != nil || ms <= 0 || ms > 300 {
			t.Errorf("the page needed %.0f ms: %v", ms, err)
		}
	}

	t.Run("page load", func(t *testing.T) {
		ctx, base, log := start(t, false)
		open(t, ctx, base+"/slow?name=a")
		waitFor(t, ctx, "Loading", says("a: Loading"))
		waitFor(t, ctx, "the result", says("a: report of a"))
		quickPage(t, ctx)
		works(t, log, 1)
		if log.count("page") != 1 || log.count("socket") != 1 || !strings.Contains(log.String(), `dest="document"`) {
			t.Errorf("requests:\n%s", log)
		}
	})

	t.Run("a reload is as quick", func(t *testing.T) {
		ctx, base, log := start(t, false)
		for range 2 {
			open(t, ctx, base+"/slow?name=a")
			waitFor(t, ctx, "the result", says("a: report of a"))
			quickPage(t, ctx)
		}
		works(t, log, 2)
	})

	for _, path := range []string{"/slow", "/canonical"} {
		t.Run("without JavaScript at "+path, func(t *testing.T) {
			ctx, base, log := start(t, false)
			if err := chromedp.Run(ctx, emulation.SetScriptExecutionDisabled(true)); err != nil {
				t.Fatal(err)
			}
			open(t, ctx, base+path+"?name=a%26b")
			var text string
			for range 50 {
				if err := chromedp.Run(ctx, chromedp.Text("p", &text, chromedp.ByQuery)); err == nil && text == "a&b: report of a&b" {
					break
				}
				time.Sleep(100 * time.Millisecond)
			}
			if text != "a&b: report of a&b" {
				t.Errorf("the page shows %q", text)
			}
			works(t, log, 1)
			if log.count("page") != 2 {
				t.Errorf("requests:\n%s", log)
			}
		})
	}

	t.Run("a frame without scripts", func(t *testing.T) {
		ctx, base, log := start(t, false)
		open(t, ctx, base+"/frame")
		var frames []*cdp.Node
		if err := chromedp.Run(ctx, chromedp.Nodes("iframe", &frames, chromedp.ByQuery)); err != nil {
			t.Fatal(err)
		}
		var text string
		if err := chromedp.Run(ctx,
			chromedp.Click(`a[href$="lvt-wait=1"]`, chromedp.ByQuery, chromedp.FromNode(frames[0])),
			chromedp.Sleep(2*time.Second),
			chromedp.Nodes("iframe", &frames, chromedp.ByQuery)); err != nil {
			t.Fatalf("%v\n%s", err, log)
		}
		if err := chromedp.Run(ctx, chromedp.Text("p", &text, chromedp.ByQuery, chromedp.FromNode(frames[0]))); err != nil || text != "f: report of f" {
			t.Errorf("the frame shows %q: %v\n%s", text, err, log)
		}
	})

	t.Run("without a WebSocket", func(t *testing.T) {
		ctx, base, log := start(t, false, lt.WithWebSocketDisabled())
		open(t, ctx, base+"/slow?name=a")
		waitFor(t, ctx, "Loading", says("a: Loading"))
		waitFor(t, ctx, "the result", says("a: report of a"))
		quickPage(t, ctx)
		works(t, log, 1)
	})

	t.Run("a click without a WebSocket", func(t *testing.T) {
		ctx, base, log := start(t, false, lt.WithWebSocketDisabled())
		open(t, ctx, base+"/slow?name=a")
		waitFor(t, ctx, "the client", `liveTemplateClient?.useHTTP&&!document.querySelector("button").disabled`)
		if err := chromedp.Run(ctx, chromedp.Click("button", chromedp.ByQuery)); err != nil {
			t.Fatal(err)
		}
		waitFor(t, ctx, "the answer", says("said: report of a"))
		time.Sleep(1500 * time.Millisecond) // the first request also ended
		waitFor(t, ctx, "the answer still", says("said: report of a"))
		if text := log.String(); strings.Index(text, "POST") > strings.Index(text, "end of json") {
			t.Errorf("the click waited:\n%s", text)
		}
	})

	t.Run("link", func(t *testing.T) {
		ctx, base, log := start(t, false)
		open(t, ctx, base+"/")
		waitFor(t, ctx, "the first page", says(": nothing to load")+`&&liveTemplateClient.isReady()`)
		clicked := time.Now()
		if err := chromedp.Run(ctx, chromedp.Click("a", chromedp.ByQuery)); err != nil {
			t.Fatal(err)
		}
		waitFor(t, ctx, "Loading", says("link: Loading"))
		if d := time.Since(clicked); d > 900*time.Millisecond {
			t.Errorf("the click waited %v for the page", d)
		}
		waitFor(t, ctx, "the result", says("link: report of link"))
		works(t, log, 1)
	})

	t.Run("fetched before the click", func(t *testing.T) {
		ctx, base, log := start(t, false)
		open(t, ctx, base+"/")
		waitFor(t, ctx, "the first page", says(": nothing to load"))
		if err := chromedp.Run(ctx, chromedp.Evaluate(`{const l=document.createElement("link");l.rel="prefetch";l.href="/slow?name=p";document.head.append(l)}`, nil)); err != nil {
			t.Fatal(err)
		}
		time.Sleep(1500 * time.Millisecond)
		open(t, ctx, base+"/slow?name=p")
		waitFor(t, ctx, "the result", says("p: report of p"))
		works(t, log, 2) // one for the page that the browser fetched, which it does not use
		if !strings.Contains(log.String(), `purpose="prefetch"`) {
			t.Errorf("requests:\n%s", log)
		}
	})

	t.Run("an address without TLS", func(t *testing.T) {
		ctx, base, log := start(t, true)
		open(t, ctx, base+"/slow?name=a")
		waitFor(t, ctx, "the result", says("a: report of a"))
		works(t, log, 2) // the page load waits, because the server does not know that it is a browser
	})
}
