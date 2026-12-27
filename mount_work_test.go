package livetemplate

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type reportState struct {
	Q      string
	Report string
	Shared string `lvt:"persist,sync"`
	Note   string
}

// reportController loads the report of a page in the background. Each call of the work waits for
// a value of results.
type reportController struct {
	mu      sync.Mutex
	started int
	ended   int // by the context
	mounts  int
	mount   func(s reportState, ctx *Context) (reportState, error) // before Async, or nil
	work    func(ctx context.Context, n int, q string) (string, error)
	apply   func(s reportState, ctx *Context, result string, err error) (reportState, error) // or nil
}

func (c *reportController) Mount(s reportState, ctx *Context) (reportState, error) {
	c.mu.Lock()
	c.mounts++
	n := c.mounts
	c.mu.Unlock()
	s.Q, s.Report = ctx.GetString("q"), "Loading"
	if c.mount != nil {
		var err error
		if s, err = c.mount(s, ctx); err != nil {
			return s, err
		}
	}
	if s.Report != "Loading" {
		return s, nil
	}
	q := s.Q
	Async(ctx, func(ctx context.Context) (string, error) {
		c.mu.Lock()
		c.started++
		c.mu.Unlock()
		result, err := c.work(ctx, n, q)
		if ctx.Err() != nil {
			c.mu.Lock()
			c.ended++
			c.mu.Unlock()
		}
		return result, err
	}, func(s reportState, result string, err error) (reportState, error) {
		if c.apply != nil {
			return c.apply(s, ctx, result, err)
		}
		if err != nil {
			return s, err
		}
		s.Report = result
		return s, nil
	})
	return s, nil
}

func (c *reportController) Say(s reportState, ctx *Context) (reportState, error) {
	s.Note = "said with " + s.Report
	ctx.SetFlash("done", "Saved it")
	return s, nil
}

func (c *reportController) Fail(s reportState, _ *Context) (reportState, error) {
	return s, NewFieldError("note", errors.New("too short"))
}

func (c *reportController) Break(s reportState, _ *Context) (reportState, error) {
	return s, errors.New("not saved")
}

func (c *reportController) Count(s reportState, ctx *Context) (reportState, error) {
	Async(ctx, func(context.Context) (string, error) { return "counted", nil }, func(s reportState, text string, err error) (reportState, error) {
		s.Note = text
		return s, err
	})
	return s, nil
}

func (c *reportController) Share(s reportState, ctx *Context) (reportState, error) {
	s.Shared = ctx.GetString("value")
	return s, nil
}

func (c *reportController) Add(s reportState, _ *Context) (reportState, error) {
	s.Shared += "x"
	return s, nil
}

func (c *reportController) SignOut(_ reportState, ctx *Context) (reportState, error) {
	return reportState{}, ctx.EndSession()
}

func (c *reportController) Go(s reportState, ctx *Context) (reportState, error) {
	return s, ctx.Redirect("/other", http.StatusSeeOther)
}

func (c *reportController) count() (started, ended, mounts int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.started, c.ended, c.mounts
}

const slowTemplate = `<!DOCTYPE html><html><head><title>S</title></head><body><p>{{.Q}} [{{.Report}}] {{.Note}} {{.Shared}}</p>` +
	`{{if .lvt.Pending}}<i>pending</i>{{end}}<b>{{.lvt.Error "_general"}}{{.lvt.Error "note"}}{{.lvt.Flash "done"}}</b></body></html>`

// quick gives the result after a short time, with the number of the Mount in it.
func quick(ctx context.Context, n int, q string) (string, error) {
	select {
	case <-time.After(20 * time.Millisecond):
	case <-ctx.Done():
	}
	return fmt.Sprintf("report %d of %s", n, q), ctx.Err()
}

func newSlowServer(t *testing.T, c *reportController, opts ...Option) (*httptest.Server, LiveHandler) {
	t.Helper()
	srv, _, h := setupTopicServerH(t, c, AsState(&reportState{}), slowTemplate, append([]Option{WithAuthenticator(headerGroupAuth{})}, opts...)...)
	(&endServer{h: h.(*liveHandler)}).alone(t.Name()) // EndSession also uses the stores of other tests
	return srv, h
}

func slowGet(t *testing.T, srv *httptest.Server, address string, header http.Header) (*http.Response, string) {
	t.Helper()
	if header == nil {
		header = http.Header{}
	}
	if header.Get("Accept") == "" {
		header.Set("Accept", "text/html")
	}
	return (&browserPage{srv: srv, group: "g1"}).do(t, http.MethodGet, address, nil, header)
}

var asPage = http.Header{"Sec-Fetch-Dest": {"document"}}

// until reads messages until one has want, and gives the text of all.
func (tb *tab) until(t *testing.T, want string) (all string) {
	t.Helper()
	for range 50 {
		text := asText(tb.next(t, want))
		if all += text; strings.Contains(text, want) {
			return all
		}
	}
	t.Fatalf("50 messages have no %q: %s", want, all)
	return ""
}

func eventually(t *testing.T, what string, is func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !is(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal(what)
		}
	}
}

func noneLeft(t *testing.T, before int) {
	t.Helper()
	eventually(t, "a goroutine of the work is left", func() bool { return runtime.NumGoroutine() <= before })
}

// TestAsyncInMount: the work of Mount runs one time for each page load and each cause, after
// the browser got the page, and an old result never comes over a new one.
func TestAsyncInMount(t *testing.T) {
	t.Run("page load and connection", func(t *testing.T) {
		c := &reportController{work: quick}
		srv, _ := newSlowServer(t, c)
		res, html := slowGet(t, srv, "/?q=a", asPage)
		wantIn(t, "the page", html, "[Loading]", "<i>pending</i>", `<head><noscript><meta http-equiv="refresh" content="0;url=?q=a&amp;lvt-wait=1"></noscript>`,
			`</html><noscript><a href="?q=a&amp;lvt-wait=1">Load the full page</a></noscript>`)
		if vary := strings.Join(res.Header.Values("Vary"), ", "); res.StatusCode != http.StatusOK || !strings.Contains(vary, "Sec-Fetch-Dest, Cookie, X-Lvt-Page") {
			t.Errorf("status %d, Vary %q", res.StatusCode, vary)
		}
		if started, _, _ := c.count(); started != 0 {
			t.Fatal("the page load started the work")
		}
		tb := openTab(t, srv, "/?q=a", "g1")
		wantIn(t, "the first tree", asText(tb.first), "Loading", "pending")
		all := tb.until(t, "report 2 of a")
		if strings.Contains(all, "pending") {
			t.Errorf("the result still says pending: %s", all)
		}
		tb.expectNothing(t, "after the result")
		if started, _, _ := c.count(); started != 1 {
			t.Errorf("the work ran %d times, want 1", started)
		}
	})

	t.Run("link, Remount and tab sync", func(t *testing.T) {
		c := &reportController{work: quick}
		c.mount = func(s reportState, ctx *Context) (reportState, error) { return s, ctx.Subscribe("reports") }
		srv, h := newSlowServer(t, c, WithOpenTopics())
		a := openTab(t, srv, "/?q=a", "g1")
		b := openTab(t, srv, "/?q=b", "g1")
		a.until(t, "report 1 of a")
		b.until(t, "report 2 of b")
		a.send(t, actionNavigate, map[string]any{"q": "c"})
		wantIn(t, "a link", a.until(t, "report 3 of c"), "Loading", "pending")
		a.send(t, "share", map[string]any{"value": "x"})
		sync := b.until(t, "report 4 of b")
		if err := h.Remount("reports"); err != nil {
			t.Fatal(err)
		}
		if all := sync + a.until(t, " of c") + b.until(t, " of b"); strings.Contains(all, "pending") {
			t.Errorf("a page with a result says pending again: %s", all)
		}
		if started, _, mounts := c.count(); started != 6 || mounts != 6 {
			t.Errorf("%d works of %d Mounts, want 6", started, mounts)
		}
	})

	t.Run("a new Mount ends the work of the old one", func(t *testing.T) {
		c := &reportController{}
		c.work = func(ctx context.Context, n int, q string) (string, error) {
			if q == "slow" {
				<-ctx.Done()
				return "old", nil // it does not say that it stopped
			}
			return quick(ctx, n, q)
		}
		srv, _ := newSlowServer(t, c)
		tb := openTab(t, srv, "/?q=slow", "g1")
		eventually(t, "the work did not start", func() bool { started, _, _ := c.count(); return started == 1 })
		tb.send(t, actionNavigate, map[string]any{"q": "new"})
		all := tb.until(t, "report 2 of new")
		if strings.Contains(all, "old") || strings.Contains(all[strings.LastIndex(all, "report"):], "pending") {
			t.Errorf("messages: %s", all)
		}
		tb.expectNothing(t, "after the new result")
		tb.send(t, actionFull, nil)
		if text := asText(tb.next(t, "the full page")); strings.Contains(text, "pending") {
			t.Errorf("the page still says pending: %s", text)
		}
		eventually(t, "the old work did not end", func() bool { _, ended, _ := c.count(); return ended == 1 })
	})

	t.Run("a result that waits in the queue does not come over a new Mount", func(t *testing.T) {
		gate := make(chan struct{})
		c := &reportController{work: quick}
		c.mount = func(s reportState, _ *Context) (reportState, error) {
			if s.Q == "cached" {
				<-gate
				s.Report = "from the cache"
			}
			return s, nil
		}
		srv, _ := newSlowServer(t, c)
		tb := openTab(t, srv, "/?q=a", "g1")
		tb.send(t, actionNavigate, map[string]any{"q": "cached"})
		time.Sleep(100 * time.Millisecond) // the result of the first Mount is ready
		close(gate)
		if all := tb.until(t, "from the cache"); strings.Contains(all, "pending") {
			t.Errorf("the page still says pending: %s", all)
		}
		tb.expectNothing(t, "after a Mount without work")
	})

	t.Run("the Async of an action beside it", func(t *testing.T) {
		gate := make(chan struct{})
		c := &reportController{work: func(ctx context.Context, n int, q string) (string, error) {
			select {
			case <-gate:
			case <-ctx.Done():
			}
			return quick(ctx, n, q)
		}}
		srv, _ := newSlowServer(t, c)
		tb := openTab(t, srv, "/?q=a", "g1")
		tb.send(t, "count", nil)
		tb.until(t, "counted")
		close(gate)
		tb.until(t, "report 1 of a")
	})

	t.Run("a refused topic starts no work", func(t *testing.T) {
		c := &reportController{work: quick}
		ready := make(chan struct{})
		close(ready)
		srv, _, _ := setupTopicServerH(t, refusedWorkController{readyController{c, ready}}, AsState(&reportState{}), slowTemplate, WithAuthenticator(headerGroupAuth{}))
		tb := openTab(t, srv, "/", "g1") // the first message is the refusal
		wantIn(t, "the refusal", asText(tb.first), "topic_forbidden")
		if text := asText(tb.next(t, "the page")); strings.Contains(text, "pending") {
			t.Errorf("the page waits for work: %s", text)
		}
		tb.expectNothing(t, "after the page")
		if started, _, _ := c.count(); started != 0 {
			t.Error("the work ran")
		}
	})
}

// refusedWorkController asks for the work before a topic that the app refuses.
type refusedWorkController struct{ readyController }

func (r refusedWorkController) Mount(s reportState, ctx *Context) (reportState, error) {
	s, err := r.readyController.Mount(s, ctx)
	return s, errors.Join(err, ctx.Subscribe("room/1"))
}

// TestAsyncInMountRemounts: with Remounts that come faster than the work ends, the page still
// gets results, two of three works show one, and the last result is the newest.
func TestAsyncInMountRemounts(t *testing.T) {
	const slow = 120 * time.Millisecond
	var mu sync.Mutex
	runs, most := 0, 0
	c := &reportController{work: func(ctx context.Context, n int, q string) (string, error) {
		mu.Lock()
		runs++
		most = max(most, runs)
		mu.Unlock()
		defer func() { mu.Lock(); runs--; mu.Unlock() }()
		select {
		case <-time.After(slow):
			return fmt.Sprintf("report %d", n), nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}}
	c.mount = func(s reportState, ctx *Context) (reportState, error) { return s, ctx.Subscribe("reports") }
	srv, h := newSlowServer(t, c, WithOpenTopics())
	tb := openTab(t, srv, "/", "g1")
	results, end := 0, time.Now().Add(3*time.Second)
	go func() {
		for time.Now().Before(end) {
			_ = h.Remount("reports")
			time.Sleep(10 * time.Millisecond)
		}
	}()
	last := ""
	for {
		select {
		case m := <-tb.updates:
			if last = asText(m); strings.Contains(last, "report") {
				results++
			}
			continue
		case <-time.After(time.Second):
		}
		break
	}
	started, _, mounts := c.count()
	t.Logf("%d Mounts, %d works, at most %d at a time, %d results", mounts, started, most, results)
	if results < 5 || started > 2*results+2 || most > 2 { // 2: one that has to stop, and the next one
		t.Errorf("%d results of %d works, and %d ran at the same time", results, started, most)
	}
	if want := fmt.Sprintf("report %d", mounts); !strings.Contains(last, want) {
		t.Errorf("the last message is %s, want %q", last, want)
	}
}

// gatedWork gives a result for each value of gate.
func gatedWork(gate chan struct{}) func(context.Context, int, string) (string, error) {
	return func(ctx context.Context, n int, _ string) (string, error) {
		select {
		case <-gate:
		case <-ctx.Done():
		}
		return fmt.Sprintf("report %d", n), ctx.Err()
	}
}

// TestAsyncInMountNewestWaits: Mount itself never waits. The first Remount ends the work, the
// next ones wait for the end of the new work, and only the newest of them gets a turn.
func TestAsyncInMountNewestWaits(t *testing.T) {
	gate := make(chan struct{})
	var isEmpty atomic.Bool
	c := &reportController{work: gatedWork(gate)}
	c.mount = func(s reportState, ctx *Context) (reportState, error) {
		if isEmpty.Load() {
			s.Report = "nothing to load"
		}
		return s, ctx.Subscribe("reports")
	}
	srv, h := newSlowServer(t, c, WithOpenTopics())
	tb := openTab(t, srv, "/", "g1")
	want := func(started, stopped, mounts int) {
		t.Helper()
		eventually(t, fmt.Sprintf("want %d works of %d Mounts, and %d of them stopped", started, mounts, stopped), func() bool {
			s, e, m := c.count()
			return s == started && e == stopped && m == mounts
		})
	}
	remount := func(started, stopped, mounts int) {
		t.Helper()
		if err := h.Remount("reports"); err != nil {
			t.Fatal(err)
		}
		want(started, stopped, mounts)
	}
	want(1, 0, 1)
	remount(2, 1, 2)
	remount(2, 1, 3)
	remount(2, 1, 4)
	tb.send(t, actionFull, nil)
	wantIn(t, "the page before its first result", tb.until(t, `"action":"`+actionFull), "pending")
	gate <- struct{}{}
	if all := tb.until(t, "report 2"); strings.Contains(all, "report 1") {
		t.Errorf("the page has an old result: %s", all)
	}
	want(3, 1, 4)
	gate <- struct{}{}
	if all := tb.until(t, "report 4"); strings.Contains(all, "pending") {
		t.Errorf("the page says pending again: %s", all)
	}
	tb.expectNothing(t, "after the last result")
	remount(4, 1, 5)
	remount(5, 2, 6)
	tb.send(t, actionNavigate, nil) // a link never waits
	want(6, 3, 7)
	gate <- struct{}{}
	if all := tb.until(t, "report 7"); !strings.Contains(all, "pending") {
		t.Errorf("the page after a link did not say pending: %s", all)
	}
	remount(7, 3, 8)
	remount(8, 4, 9)
	isEmpty.Store(true)
	remount(8, 5, 10) // the last Mount decides, also without work of its own
	tb.until(t, "nothing to load")
	tb.expectNothing(t, "after a Mount without work")
}

// TestAsyncInMountFails: after a Mount with an error, no data comes for which an earlier Mount or
// OnConnect asked, and "Loading" ends.
func TestAsyncInMountFails(t *testing.T) {
	for _, onlyConnect := range []bool{false, true} {
		for name, fails := range map[string]error{"error": errors.New("no database"), "refusal": &TopicForbiddenError{Topic: "room/1"}} {
			for _, cause := range []string{"link", "Remount", "tab sync"} {
				t.Run(fmt.Sprintf("%s in a %s, only OnConnect=%v", name, cause, onlyConnect), func(t *testing.T) {
					var broken atomic.Bool
					gate := make(chan struct{})
					c := readyController{&reportController{work: gatedWork(gate)}, gate}
					c.mount = func(s reportState, ctx *Context) (reportState, error) {
						if onlyConnect {
							s.Report = "here"
						}
						if broken.Load() {
							return s, fails
						}
						return s, ctx.Subscribe("reports")
					}
					srv, _, h := setupTopicServerH(t, c, AsState(&reportState{}), slowTemplate, WithAuthenticator(headerGroupAuth{}), WithOpenTopics())
					other := openTab(t, srv, "/?q=b", "g1")
					tb := openTab(t, srv, "/?q=a", "g1")
					wantIn(t, "the first tree", asText(tb.first), "pending")
					broken.Store(true)
					switch cause {
					case "link":
						tb.send(t, actionNavigate, map[string]any{"q": "c"})
					case "Remount":
						_ = h.Remount("reports")
					default:
						other.send(t, "share", map[string]any{"value": "x"})
					}
					tb.until(t, map[string]string{"error": "no database", "refusal": "forbidden"}[name])
					close(gate)
					tb.expectNothing(t, "after the error")
					tb.send(t, actionFull, nil)
					if text := tb.until(t, `"action":"`+actionFull); strings.Contains(text, "pending") || strings.Contains(text, "connected") || strings.Contains(text, "report") {
						t.Errorf("the page is %s", text)
					}
				})
			}
		}
	}
}

// TestAsyncInMountTabSync: a tab takes the stored fields at once, also while its work runs, so
// that its next click does not write an old value.
func TestAsyncInMountTabSync(t *testing.T) {
	c := &reportController{work: gatedWork(make(chan struct{}))}
	srv, _ := newSlowServer(t, c)
	a, b := openTab(t, srv, "/", "g1"), openTab(t, srv, "/", "g1")
	for i := range 3 {
		a.send(t, "add", nil)
		wantIn(t, "the other tab", b.until(t, `"x`), strings.Repeat("x", i+1))
	}
	b.send(t, "add", nil)
	b.until(t, "xxxx")
}

// readyController asks for work in OnConnect too.
type readyController struct {
	*reportController
	gate chan struct{}
}

func (c readyController) OnConnect(s reportState, ctx *Context) (reportState, error) {
	Async(ctx, func(ctx context.Context) (string, error) {
		select {
		case <-c.gate:
		case <-ctx.Done():
		}
		return "connected", ctx.Err()
	}, func(s reportState, text string, err error) (reportState, error) {
		s.Note = text
		return s, err
	})
	return s, nil
}

// TestAsyncInOnConnect: OnConnect runs one time for a connection. So its work goes on when Mount
// runs again, and no Remount waits for it.
func TestAsyncInOnConnect(t *testing.T) {
	for _, both := range []bool{false, true} {
		t.Run(fmt.Sprintf("Mount too=%v", both), func(t *testing.T) {
			c := readyController{&reportController{work: quick}, make(chan struct{})}
			c.mount = func(s reportState, ctx *Context) (reportState, error) {
				if !both {
					s.Report = "here"
				}
				return s, ctx.Subscribe("reports")
			}
			srv, _, h := setupTopicServerH(t, c, AsState(&reportState{}), slowTemplate, WithAuthenticator(headerGroupAuth{}), WithOpenTopics())
			tb := openTab(t, srv, "/?q=a", "g1")
			wantIn(t, "the first tree", asText(tb.first), "pending")
			page := func(want string) {
				t.Helper()
				time.Sleep(150 * time.Millisecond)
				tb.send(t, actionFull, nil)
				wantIn(t, "the page", tb.until(t, `"action":"`+actionFull), want, "pending")
			}
			result := func(n int, q string) string {
				if both {
					return fmt.Sprintf("report %d of %s", n, q)
				}
				return "here"
			}
			page(result(1, "a"))
			for range 2 {
				if err := h.Remount("reports"); err != nil {
					t.Fatal(err)
				}
			}
			page(result(3, "a"))
			tb.send(t, actionNavigate, map[string]any{"q": "b"})
			page(result(4, "b"))
			close(c.gate)
			tb.until(t, "connected")
			tb.send(t, actionFull, nil)
			if text := tb.until(t, `"action":"`+actionFull); strings.Contains(text, "pending") || !strings.Contains(text, "connected") {
				t.Errorf("the last page is %s", text)
			}
		})
	}
}

// TestAsyncInMountTabs: a result that changes a field with sync does not make two tabs run
// Mount in turn forever.
func TestAsyncInMountTabs(t *testing.T) {
	c := &reportController{work: quick}
	c.apply = func(s reportState, _ *Context, result string, err error) (reportState, error) {
		s.Report, s.Shared = result, result
		return s, err
	}
	srv, _ := newSlowServer(t, c)
	a, b := openTab(t, srv, "/?q=a", "g1"), openTab(t, srv, "/?q=b", "g1")
	a.until(t, "report 1 of a")
	b.until(t, "report 2 of b")
	a.expectNothing(t, "after the result of the other tab")
	b.expectNothing(t, "after both results")
	if _, _, mounts := c.count(); mounts != 2 {
		t.Errorf("%d Mounts, want 2", mounts)
	}
}

// TestAsyncInMountOverHTTP: a request that gets no result later waits for the work.
func TestAsyncInMountOverHTTP(t *testing.T) {
	form := func(p *browserPage, address, action string) (*http.Response, string) {
		return p.do(t, http.MethodPost, address, strings.NewReader(url.Values{"lvt-action": {action}}.Encode()), http.Header{
			"Content-Type": {"application/x-www-form-urlencoded"}, "Accept": {"text/html"}, "Referer": {p.srv.URL + address},
		})
	}
	t.Run("who waits", func(t *testing.T) {
		for _, tc := range []struct {
			name, address string
			header        http.Header
			waits         bool
		}{
			{"curl", "/?q=a", http.Header{"Accept": {"*/*"}}, true},
			{"robot", "/?q=a", nil, true},
			{"fetch of a script", "/?q=a", http.Header{"Sec-Fetch-Dest": {"empty"}}, true},
			{"JSON", "/?q=a", http.Header{"Accept": {"application/json"}, "Sec-Fetch-Dest": {"empty"}}, true},
			{"no JavaScript", "/?q=a&lvt-wait=1", asPage, true},
			{"no JavaScript, and the parameter is lost", "/?q=a", http.Header{"Sec-Fetch-Dest": {"document"}, "Cookie": {"lvt-wait=1"}}, true},
			{"browser", "/?q=a", asPage, false},
			{"frame", "/?q=a", http.Header{"Sec-Fetch-Dest": {"iframe"}}, false},
			{"link of the client", "/?q=a", http.Header{"Sec-Fetch-Dest": {"empty"}, pageHeader: {"x"}, "Cookie": {"lvt-wait=1"}}, false},
		} {
			for _, opt := range []struct {
				name string
				opts []Option
			}{{"socket", nil}, {"no socket", []Option{WithWebSocketDisabled()}}} {
				t.Run(tc.name+"/"+opt.name, func(t *testing.T) {
					c := &reportController{work: quick}
					srv, _ := newSlowServer(t, c, opt.opts...)
					res, body := slowGet(t, srv, tc.address, tc.header.Clone())
					started, _, _ := c.count()
					if tc.waits {
						wantIn(t, "the answer", body, "report 1 of a")
						if strings.Contains(body, "pending") || strings.Contains(body, "noscript") || started != 1 {
							t.Errorf("%d works, and the answer %s", started, body)
						}
					} else {
						wantIn(t, "the answer", body, "[Loading]", "<i>pending</i>")
						if started != 0 || strings.Contains(body, "noscript") != (tc.header.Get(pageHeader) == "") {
							t.Errorf("%d works, and the answer %s", started, body)
						}
					}
					if isJSON := strings.HasPrefix(body, "{"); !isJSON && !strings.Contains(strings.Join(res.Header.Values("Vary"), " "), "Sec-Fetch-Dest") {
						t.Errorf("Vary %q", res.Header.Values("Vary"))
					}
				})
			}
		}
	})

	t.Run("an app without work has the same answer as before", func(t *testing.T) {
		c := &reportController{work: quick, mount: func(s reportState, _ *Context) (reportState, error) { s.Report = "here"; return s, nil }}
		srv, _ := newSlowServer(t, c)
		res, body := slowGet(t, srv, "/?q=a", asPage)
		if vary := res.Header.Values("Vary"); len(vary) != 1 || vary[0] != "Accept" || strings.Contains(body, "noscript") {
			t.Errorf("Vary %q: %s", vary, body)
		}
	})

	t.Run("the app does not see lvt-wait", func(t *testing.T) {
		c := &reportController{work: quick}
		c.mount = func(s reportState, ctx *Context) (reportState, error) {
			if ctx.Has("lvt-wait") || strings.Contains(ctx.ConnectRequest().URL.String()+ctx.ConnectRequest().RequestURI, "lvt-wait") {
				t.Errorf("Mount sees %v at %s", ctx.data, ctx.ConnectRequest().RequestURI)
			}
			return s, nil
		}
		srv, _ := newSlowServer(t, c)
		slowGet(t, srv, "/?lvt-wait=1&q=a", asPage)
		slowGet(t, srv, "/?lvt-wait=1", asPage)
	})

	t.Run("a form without JavaScript", func(t *testing.T) {
		c := &reportController{work: quick}
		srv, _ := newSlowServer(t, c)
		p := &browserPage{srv: srv, group: "g1"}
		res, body := form(p, "/?q=a&lvt-wait=1", "fail")
		wantIn(t, "a form with an error", body, "report 1 of a", "too short")
		if res.StatusCode != http.StatusOK || strings.Contains(body, "noscript") {
			t.Errorf("status %d: %s", res.StatusCode, body)
		}
		// The errors of a form do not come back after a reload.
		if _, body = slowGet(t, srv, "/?q=a&lvt-wait=1", asPage); strings.Contains(body, "too short") {
			t.Errorf("the reload has the old error: %s", body)
		}
		// The first page takes the cookie of the flash, and the browser loads it again.
		res, _ = form(p, "/?q=a", "say")
		if to := res.Header.Get("Location"); res.StatusCode != http.StatusSeeOther || to != "./?q=a" {
			t.Errorf("status %d, Location %q", res.StatusCode, to)
		}
		flash := asPage.Clone()
		flash.Set("Cookie", flashCookieName+"="+cookieOf(res, flashCookieName))
		res, body = slowGet(t, srv, "/?q=a", flash.Clone())
		wantIn(t, "the first page", body, "[Loading]", "Saved it", "noscript")
		wait := cookieOf(res, waitParam)
		wantIn(t, "the cookies", strings.Join(res.Header.Values("Set-Cookie"), "\n"), "lvt-wait=1; Path=/; Max-Age=30; SameSite=Lax")
		_, body = slowGet(t, srv, "/?q=a&lvt-wait=1", asPage)
		wantIn(t, "the second page", body, "report", "Saved it")
		if _, body = slowGet(t, srv, "/?q=a&lvt-wait=1", asPage); strings.Contains(body, "Saved it") {
			t.Errorf("the flash comes two times: %s", body)
		}
		// With the cookie of the first page, the page after a form has the result at once.
		flash.Set("Cookie", flash.Get("Cookie")+"; "+waitParam+"="+wait)
		_, body = slowGet(t, srv, "/?q=a", flash.Clone())
		wantIn(t, "the page after a form", body, "report", "Saved it")
		flash.Set("Cookie", waitParam+"="+wait)
		if _, body = slowGet(t, srv, "/?q=a", flash); strings.Contains(body, "Saved it") {
			t.Errorf("the flash comes two times: %s", body)
		}
	})

	t.Run("an action over HTTP", func(t *testing.T) {
		c := &reportController{work: quick}
		srv, _ := newSlowServer(t, c, WithWebSocketDisabled())
		p := &browserPage{srv: srv, group: "g1"}
		wantIn(t, "the answer", p.post(t, "/?q=a", "say", "x", "y"), "said with Loading", "report 1 of a") // as on a WebSocket
	})

	t.Run("status and cookies of Mount", func(t *testing.T) {
		for q, want := range map[string]int{"missing": 404, "redirect": 303, "broken": 500, "cookie": 200} {
			c := &reportController{work: quick}
			c.mount = func(s reportState, ctx *Context) (reportState, error) {
				switch s.Q {
				case "missing":
					return s, ErrNotFound
				case "broken":
					return s, errors.New("broken")
				case "redirect":
					Async(ctx, func(context.Context) (string, error) { t.Error("work after a redirect"); return "", nil }, func(s reportState, _ string, _ error) (reportState, error) { return s, nil })
					return s, ctx.Redirect("/other", http.StatusSeeOther)
				}
				return s, ctx.SetCookie(&http.Cookie{Name: "visited", Value: "yes"})
			}
			srv, _ := newSlowServer(t, c)
			for _, header := range []http.Header{asPage, {}} {
				res, _ := slowGet(t, srv, "/?q="+q, header.Clone())
				if res.StatusCode != want || q == "cookie" && cookieOf(res, "visited") != "yes" {
					t.Errorf("%s: status %d, cookies %v", q, res.StatusCode, res.Cookies())
				}
			}
		}
	})

	t.Run("the end of the work", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			work   func() (string, error)
			apply  func(s reportState, ctx *Context, result string, err error) (reportState, error)
			status int
			page   string
		}{
			{"the work has an error", func() (string, error) { return "", errors.New("no report") }, nil, 500, "[Loading]  </p><b>no report"},
			{"apply shows the error", func() (string, error) { return "", errors.New("no report") },
				func(s reportState, _ *Context, _ string, err error) (reportState, error) {
					s.Report = err.Error()
					return s, nil
				}, 200, "[no report]"},
			{"panic in the work", func() (string, error) { panic("boom") }, nil, 500, "[Loading]  </p><b>" + errPanicked.Error()},
			{"the goroutine ends", func() (string, error) { runtime.Goexit(); return "", nil }, nil, 500, "[Loading]  </p><b>" + errPanicked.Error()},
			{"panic in apply", func() (string, error) { return "x", nil },
				func(reportState, *Context, string, error) (reportState, error) { panic("boom") }, 500, "[Loading]  </p><b>" + errPanicked.Error()},
			{"nothing there", func() (string, error) { return "", ErrNotFound }, nil, 404, "404 page not found"},
			{"redirect, which is only for Mount", func() (string, error) { return "/other", nil },
				func(s reportState, ctx *Context, to string, _ error) (reportState, error) {
					return s, ctx.Redirect(to, http.StatusSeeOther)
				}, 500, ErrNoHTTPContext.Error()},
		} {
			t.Run(tc.name, func(t *testing.T) {
				c := &reportController{apply: tc.apply, work: func(context.Context, int, string) (string, error) { return tc.work() }}
				srv, _ := newSlowServer(t, c)
				res, body := slowGet(t, srv, "/", nil)
				if res.StatusCode != tc.status || !strings.Contains(body, tc.page) {
					t.Errorf("status %d, want %d with %q: %s", res.StatusCode, tc.status, tc.page, body)
				}
			})
		}
	})

	t.Run("the work and the action have an error", func(t *testing.T) {
		c := &reportController{work: func(context.Context, int, string) (string, error) { return "", errors.New("no report") }}
		srv, _ := newSlowServer(t, c)
		p := &browserPage{srv: srv, group: "g1"}
		_, body := form(p, "/", "fail")
		wantIn(t, "the page of the form", body, "too short", "no report")
		wantIn(t, "the answer", p.post(t, "/", "fail", "x", "y"), "too short", "no report", `"success":false`)
		wantIn(t, "the answer", p.post(t, "/", "say", "x", "y"), "said with", `"success":true`)
		_, body = form(p, "/", "break")
		wantIn(t, "the page of a form that has an error for the full page", body, "not saved")
	})

	t.Run("stored fields", func(t *testing.T) {
		c := &reportController{work: quick, apply: func(s reportState, _ *Context, result string, err error) (reportState, error) {
			s.Report, s.Shared = result, "stored "+result
			return s, err
		}}
		srv, _ := newSlowServer(t, c)
		slowGet(t, srv, "/?q=a", nil)
		c.mount = func(s reportState, _ *Context) (reportState, error) { s.Report = s.Shared; return s, nil }
		_, body := slowGet(t, srv, "/?q=a", nil)
		wantIn(t, "the next page", body, "[stored report 1 of a]")
	})

	t.Run("all parts load at the same time", func(t *testing.T) {
		var both sync.WaitGroup
		both.Add(2)
		c := &reportController{work: func(context.Context, int, string) (string, error) { both.Done(); both.Wait(); return "a", nil }}
		c.mount = func(s reportState, ctx *Context) (reportState, error) {
			Async(ctx, func(context.Context) (string, error) { both.Done(); both.Wait(); return "b", nil },
				func(s reportState, r string, _ error) (reportState, error) { s.Note = "part " + r; return s, nil })
			return s, nil
		}
		srv, _ := newSlowServer(t, c)
		_, body := slowGet(t, srv, "/", nil)
		wantIn(t, "the page", body, "[a] part b")
	})
}

// TestAsyncInMountActionFirst: over HTTP, an action runs and is saved before the wait for the
// work of Mount, and an answer without the page does not wait.
func TestAsyncInMountActionFirst(t *testing.T) {
	asForm := http.Header{"Content-Type": {"application/x-www-form-urlencoded"}, "Accept": {"text/html"}}
	asJSON := http.Header{"Content-Type": {"application/x-www-form-urlencoded"}, "Accept": {"application/json"}}
	for _, tc := range []struct {
		name, body string
		header     http.Header
		status     int
	}{
		{"a form that works", "lvt-action=add", asForm, http.StatusSeeOther},
		{"a redirect of a form", "lvt-action=go", asForm, http.StatusSeeOther},
		{"a redirect of an action", "lvt-action=go", asJSON, http.StatusSeeOther},
		{"the end of the session", "lvt-action=signOut", asJSON, http.StatusOK},
		{"a dialog button without a method", `{"action":"nothing","dialog":true}`, http.Header{"Content-Type": {"application/json"}, "Accept": {"application/json"}}, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &reportController{work: func(context.Context, int, string) (string, error) { t.Error("the work ran"); return "", nil }}
			srv, _ := newSlowServer(t, c)
			p := &browserPage{srv: srv, group: "g1"}
			if res, text := p.do(t, http.MethodPost, "/", strings.NewReader(tc.body), tc.header); res.StatusCode != tc.status {
				t.Errorf("status %d: %s", res.StatusCode, text)
			}
		})
	}
	t.Run("clicks at the same time", func(t *testing.T) {
		gate := make(chan struct{})
		c := &reportController{work: gatedWork(gate)}
		srv, _ := newSlowServer(t, c)
		p := &browserPage{srv: srv, group: "g1"}
		var all sync.WaitGroup
		for i := range 3 {
			all.Go(func() {
				res, text := p.do(t, http.MethodPost, "/", strings.NewReader("lvt-action=add"), asJSON)
				if res.StatusCode != http.StatusOK || strings.Contains(text, `"3":`) && !strings.Contains(text, `"xxx"`) {
					t.Errorf("status %d, and the answer has not all clicks: %s", res.StatusCode, text)
				}
			})
			eventually(t, "the click did not run", func() bool { started, _, _ := c.count(); return started == i+1 })
		}
		close(gate)
		all.Wait()
	})
}

// TestAsyncInMountSignOut: if the session ends while a request waits for the work, the browser
// gets no page of the last person. It loads the address again.
func TestAsyncInMountSignOut(t *testing.T) {
	for _, tc := range []struct {
		name, method, action string
		header               http.Header
		status               int
	}{
		{"page", http.MethodGet, "", http.Header{"Accept": {"text/html"}}, http.StatusSeeOther},
		{"JSON", http.MethodGet, "", http.Header{"Accept": {"application/json"}}, http.StatusServiceUnavailable},
		{"action", http.MethodPost, "say", http.Header{"Accept": {"application/json"}, "Content-Type": {"application/x-www-form-urlencoded"}}, http.StatusServiceUnavailable},
		{"form with an error", http.MethodPost, "fail", http.Header{"Accept": {"text/html"}, "Content-Type": {"application/x-www-form-urlencoded"}}, http.StatusSeeOther},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gate := make(chan struct{})
			c := &reportController{work: gatedWork(gate)}
			srv, _ := newSlowServer(t, c)
			p := &browserPage{srv: srv, group: "g1"}
			request := func() (*http.Response, string) {
				return p.do(t, tc.method, "/?q=alice", strings.NewReader(url.Values{"lvt-action": {tc.action}}.Encode()), tc.header)
			}
			done := make(chan struct{})
			go func() {
				defer close(done)
				res, body := request()
				if res.StatusCode != tc.status || strings.Contains(body, "report") {
					t.Errorf("status %d: %s", res.StatusCode, body)
				}
				if to := res.Header.Get("Location"); tc.status == http.StatusSeeOther && to != "./?q=alice" {
					t.Errorf("Location %q", to)
				}
			}()
			eventually(t, "the work did not start", func() bool { started, _, _ := c.count(); return started == 1 })
			out := http.Header{"Accept": {"application/json"}, "Content-Type": {"application/x-www-form-urlencoded"}}
			if res, body := p.do(t, http.MethodPost, "/other", strings.NewReader("lvt-action=signOut"), out); res.StatusCode != http.StatusOK {
				t.Fatalf("the sign-out: status %d: %s", res.StatusCode, body)
			}
			close(gate)
			<-done
			if res, body := request(); res.StatusCode != http.StatusOK { // no loop
				t.Errorf("the next request: status %d: %s", res.StatusCode, body)
			}
		})
	}
	t.Run("the page of the action", func(t *testing.T) {
		srv, _ := newSlowServer(t, &reportController{work: gatedWork(nil)})
		tb := openTab(t, srv, "/", "g1")
		wantIn(t, "the first tree", asText(tb.first), "pending")
		tb.send(t, "signOut", nil)
		tb.until(t, `"action":"signOut"`)
		tb.send(t, actionFull, nil)
		if text := tb.until(t, `"action":"`+actionFull); strings.Contains(text, "pending") {
			t.Errorf("no work runs, and the page is %s", text)
		}
	})
}

// TestAsyncInMountLeaves: work without an end stops when the robot leaves or a time limit of
// the app ends the request, also for 1,000 pages. A slow page is not cut by the limits of the
// server.
func TestAsyncInMountLeaves(t *testing.T) {
	endless := func(ctx context.Context, _ int, _ string) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	}
	t.Run("1,000 robots", func(t *testing.T) {
		before := runtime.NumGoroutine()
		c := &reportController{work: endless}
		tmpl := Must(New("slow", WithParseText(slowTemplate)))
		h := tmpl.Handle(c, AsState(&reportState{}))
		ctx, leave := context.WithCancel(context.Background())
		var all sync.WaitGroup
		for range 1000 {
			all.Go(func() {
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx))
				if rec.Body.Len() > 0 {
					t.Error("a robot that left got an answer")
				}
			})
		}
		eventually(t, "not all works run", func() bool { started, _, _ := c.count(); return started == 1000 })
		leave()
		all.Wait()
		eventually(t, "not all works ended", func() bool { _, ended, _ := c.count(); return ended == 1000 })
		if err := h.Shutdown(t.Context()); err != nil {
			t.Fatal(err)
		}
		noneLeft(t, before+5) // the loops of the package
	})
	t.Run("Shutdown", func(t *testing.T) {
		for name, r := range map[string]*http.Request{
			"page":   httptest.NewRequest(http.MethodGet, "/", nil),
			"action": httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"action":"say"}`)),
		} {
			c := &reportController{work: endless}
			h := Must(New("slow", WithParseText(slowTemplate))).Handle(c, AsState(&reportState{}))
			r.Header.Set("Accept", "application/json")
			r.Header.Set("Content-Type", "application/json")
			rec, done := httptest.NewRecorder(), make(chan struct{})
			go func() { defer close(done); h.ServeHTTP(rec, r) }()
			eventually(t, "the work did not start", func() bool { started, _, _ := c.count(); return started == 1 })
			if err := h.Shutdown(t.Context()); err != nil {
				t.Fatal(err)
			}
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatalf("%s: the request still waits", name)
			}
			// The action ran, so an error would make the user do it again.
			if want := map[string]int{"page": http.StatusServiceUnavailable, "action": http.StatusOK}[name]; rec.Code != want {
				t.Errorf("%s: status %d, want %d: %s", name, rec.Code, want, rec.Body)
			}
		}
	})
	t.Run("http.TimeoutHandler", func(t *testing.T) {
		c := &reportController{work: endless}
		tmpl := Must(New("slow", WithParseText(slowTemplate)))
		srv := httptest.NewServer(http.TimeoutHandler(tmpl.Handle(c, AsState(&reportState{})), 100*time.Millisecond, "too slow"))
		defer srv.Close()
		res, body := slowGet(t, srv, "/", nil)
		if res.StatusCode != http.StatusServiceUnavailable || body != "too slow" {
			t.Errorf("status %d: %s", res.StatusCode, body)
		}
		eventually(t, "the work did not end", func() bool { _, ended, _ := c.count(); return ended == 1 })
	})
	t.Run("ReadTimeout and WriteTimeout", func(t *testing.T) {
		c := &reportController{work: func(ctx context.Context, n int, q string) (string, error) {
			select {
			case <-time.After(500 * time.Millisecond):
			case <-ctx.Done():
			}
			return "slow report", ctx.Err()
		}}
		tmpl := Must(New("slow", WithParseText(slowTemplate)))
		srv := httptest.NewUnstartedServer(tmpl.Handle(c, AsState(&reportState{})))
		srv.Config.ReadTimeout, srv.Config.WriteTimeout = 200*time.Millisecond, 200*time.Millisecond
		srv.Start()
		defer srv.Close()
		for range 2 { // the second request uses the same connection
			_, body := slowGet(t, srv, "/", nil)
			wantIn(t, "the page", body, "slow report")
		}
	})
	t.Run("the limits come back for the answer", func(t *testing.T) {
		c := &reportController{work: quick}
		h := Must(New("slow", WithParseText(slowTemplate))).Handle(c, AsState(&reportState{}))
		w := &deadlineWriter{ResponseRecorder: httptest.NewRecorder()}
		ctx := context.WithValue(t.Context(), http.ServerContextKey, &http.Server{WriteTimeout: time.Minute})
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx))
		if len(w.read) != 1 || !w.read[0].IsZero() {
			t.Errorf("limits of the read %v, want none", w.read)
		}
		if len(w.write) != 2 || !w.write[0].IsZero() || time.Until(w.write[1]).Round(10*time.Second) != time.Minute {
			t.Errorf("limits of the write %v, want none and then one minute", w.write)
		}
	})
	t.Run("the socket closes", func(t *testing.T) {
		c := &reportController{work: endless}
		srv, _ := newSlowServer(t, c)
		tb := openTab(t, srv, "/", "g1")
		eventually(t, "the work did not start", func() bool { started, _, _ := c.count(); return started == 1 })
		_ = tb.ws.Close()
		eventually(t, "the work did not end", func() bool { _, ended, _ := c.count(); return ended == 1 })
	})
}

type deadlineWriter struct {
	*httptest.ResponseRecorder
	read, write []time.Time
}

func (w *deadlineWriter) SetReadDeadline(at time.Time) error { w.read = append(w.read, at); return nil }
func (w *deadlineWriter) SetWriteDeadline(at time.Time) error {
	w.write = append(w.write, at)
	return nil
}

func TestBeforePage(t *testing.T) {
	for page, want := range map[string]string{
		`<div>x</div>`:                 `|<div>x</div>`,
		`text`:                         `|text`,
		``:                             `|`,
		"\ufeff<!DOCTYPE html>\n<p>":   "\ufeff<!DOCTYPE html>\n|<p>",
		`<!doctype html><header>x`:     `<!doctype html>|<header>x`,
		`<html><body>x`:                `<html>|<body>x`,
		`<!-- <head> --><HTML><HEAD>x`: `<!-- <head> --><HTML><HEAD>|x`,
		`<html data-a="1>2"><head data-b='>' ><base href="/x">`: `<html data-a="1>2"><head data-b='>' >|<base href="/x">`,
		`<html`:     `|<html`,
		`<!-- open`: `|<!-- open`,
	} {
		at := beforePage.FindStringIndex(page)[1]
		if got := page[:at] + "|" + page[at:]; got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}

func cookieOf(res *http.Response, name string) string {
	for _, c := range res.Cookies() {
		if c.Name == name {
			return c.Value
		}
	}
	return ""
}
