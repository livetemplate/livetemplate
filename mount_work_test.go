package livetemplate

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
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
	isIdle  bool                                                   // Mount asks for no work
	saved   chan struct{}                                          // for Save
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
	if s.Report != "Loading" || c.isIdle {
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

// Save ends after saved is closed, as a slow write does.
func (c *reportController) Save(s reportState, ctx *Context) (reportState, error) {
	saved := c.saved
	Async(ctx, func(context.Context) (string, error) { <-saved; return "saved", nil }, func(s reportState, text string, err error) (reportState, error) {
		s.Note = text
		return s, err
	})
	return s, nil
}

func (c *reportController) Share(s reportState, ctx *Context) (reportState, error) {
	s.Shared = ctx.GetString("value")
	return s, nil
}

func (c *reportController) Reset(reportState, *Context) (reportState, error) {
	return reportState{}, nil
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
	t.Parallel()
	t.Run("page load and connection", func(t *testing.T) {
		c := &reportController{work: quick}
		srv, _ := newSlowServer(t, c)
		res, html := slowGet(t, srv, "/?q=a", asPage)
		wantIn(t, "the page", html, "[Loading]", "<i>pending</i>", `<head><noscript><meta name="referrer" content="same-origin"><meta http-equiv="refresh" content="0;url=?q=a&amp;lvt-wait=1"></noscript>`,
			`</html><noscript><a href="?q=a&amp;lvt-wait=1">Load the full page</a></noscript>`)
		if vary := strings.Join(res.Header.Values("Vary"), ", "); res.StatusCode != http.StatusOK || !strings.Contains(vary, "Sec-Fetch-Dest, Referer, X-Lvt-Page") {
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
		if all := tb.until(t, "report 2 of a"); strings.Contains(all, "report 1") {
			t.Errorf("the result from before the action came: %s", all)
		}
		tb.send(t, actionFull, nil)
		if text := tb.until(t, `"action":"`+actionFull); !strings.Contains(text, "counted") || !strings.Contains(text, "report 2") || strings.Contains(text, "pending") {
			t.Errorf("the page is %s", text)
		}
	})

	t.Run("an update of an upload does not end Loading", func(t *testing.T) {
		srv, _ := newSlowServer(t, &reportController{work: gatedWork(nil)}, WithUpload("doc", UploadConfig{MaxFileSize: 10}))
		tb := openTab(t, srv, "/", "g1")
		wantIn(t, "the first tree", asText(tb.first), "pending")
		if err := tb.ws.WriteJSON(map[string]any{"action": "upload_start", "upload_name": "doc",
			"files": []map[string]any{{"name": "large.txt", "type": "text/plain", "size": 100}}}); err != nil {
			t.Fatal(err)
		}
		tb.next(t, "the refusal")
		if update := asText(tb.next(t, "the update")); strings.Contains(update, `"tree":{"`) {
			t.Errorf("the refusal of a file changed the page: %s", update)
		}
	})

	t.Run("a refused topic starts no work", func(t *testing.T) {
		c := &reportController{work: quick}
		srv, _, h := setupTopicServerH(t, refusedWorkController{c}, AsState(&reportState{}), slowTemplate, WithAuthenticator(headerGroupAuth{}))
		name := pageID(h.(*liveHandler).config.Template.name, "", "/")
		for _, token := range []string{name, name + fullMark} {
			tb := openTab(t, srv, "/?lvt-page="+token, "g1") // the first message is the refusal
			wantIn(t, "the refusal", asText(tb.first), "topic_forbidden")
			if text := asText(tb.next(t, "the page")); strings.Contains(text, "pending") {
				t.Errorf("the page waits for work: %s", text)
			}
			tb.expectNothing(t, "after the page")
		}
		if started, _, _ := c.count(); started != 0 {
			t.Error("the work ran")
		}
	})
}

// refusedWorkController asks for the work before a topic that the app refuses.
type refusedWorkController struct{ *reportController }

func (r refusedWorkController) Mount(s reportState, ctx *Context) (reportState, error) {
	s, err := r.reportController.Mount(s, ctx)
	return s, errors.Join(err, ctx.Subscribe("room/1"))
}

// TestAsyncInMountRemounts: with Remounts that come faster than the work ends, the page still
// gets results, two of three works show one, and the last result is the newest.
func TestAsyncInMountRemounts(t *testing.T) {
	t.Parallel()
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
	mu.Lock()
	defer mu.Unlock()
	if mounts <= 100 || runs != 0 {
		t.Errorf("after %d Mounts, %d works still run", mounts, runs)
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

// TestAsyncInMountNewestWaits: If Mount left the state as it was, the work that runs shows its
// result, and then only the newest of the waiting Mounts gets a turn. If the state changed, the
// work ends, because its result can be of a different person, and Mount does the work itself.
func TestAsyncInMountNewestWaits(t *testing.T) {
	t.Parallel()
	gate := make(chan struct{})
	var isEmpty, isIdle atomic.Bool
	var user atomic.Value
	user.Store("alice")
	c := &reportController{work: gatedWork(gate)}
	c.mount = func(s reportState, ctx *Context) (reportState, error) {
		s.Note = user.Load().(string)
		if isEmpty.Load() {
			s.Report = "nothing to load"
		}
		c.isIdle = isIdle.Load()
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
	remount(1, 0, 2)
	remount(1, 0, 3)
	tb.send(t, actionFull, nil)
	wantIn(t, "the page before its first result", tb.until(t, `"action":"`+actionFull), "pending")
	gate <- struct{}{}
	tb.until(t, "report 1")
	want(2, 0, 3)
	gate <- struct{}{}
	if all := tb.until(t, "report 3"); strings.Contains(all, "pending") {
		t.Errorf("the page says pending again: %s", all)
	}
	tb.expectNothing(t, "after the last result")

	remount(3, 0, 4)
	remount(3, 0, 5)
	user.Store("guest")
	remount(4, 1, 6) // both the work of alice and the one that waited end
	gate <- struct{}{}
	all := tb.until(t, "report 6")
	wantIn(t, "the page of the guest", all, "guest")
	if strings.Contains(all, "report 4") || strings.Contains(all, "report 5") || strings.Contains(all, "pending") {
		t.Errorf("the guest got data of alice, or Loading over the old page: %s", all)
	}
	tb.expectNothing(t, "after the result of the guest")

	remount(5, 1, 7)
	tb.send(t, actionNavigate, nil) // a link never waits
	want(6, 2, 8)
	gate <- struct{}{}
	if all := tb.until(t, "report 8"); !strings.Contains(all, "pending") {
		t.Errorf("the page after a link did not say pending: %s", all)
	}
	remount(7, 2, 9)
	isEmpty.Store(true)
	remount(7, 3, 10) // the last Mount decides, also without work of its own
	tb.until(t, "nothing to load")
	tb.expectNothing(t, "after a Mount without work")

	isEmpty.Store(false)
	remount(8, 3, 11)
	tb.until(t, "Loading")
	isIdle.Store(true)
	remount(8, 4, 12) // also if it left the state as it was

	isIdle.Store(false)
	tb.send(t, actionNavigate, nil)
	want(9, 4, 13)
	tb.until(t, "pending")
	user.Store("bob")
	remount(10, 5, 14) // the page still has no result, and this Mount does the work itself
	tb.send(t, actionFull, nil)
	gate <- struct{}{}
	if all := tb.until(t, "report 14"); !strings.Contains(all, "bob") {
		t.Errorf("the data of bob: %s", all)
	}
	if text := tb.until(t, `"action":"`+actionFull); !strings.Contains(text, "report 14") || strings.Contains(text, "pending") {
		t.Errorf("the page of bob is %s", text)
	}
}

// TestAsyncInMountChangedBefore: a Mount of a tab sync finds a new field of a different tab, so
// the work for the old one ends.
func TestAsyncInMountChangedBefore(t *testing.T) {
	c := filterController{ended: make(chan string, 1)}
	srv := httptest.NewServer(Must(New("filter", WithParseText(`<p>{{.Filter}} [{{.Rows}}]</p>`), WithAuthenticator(headerGroupAuth{}))).Handle(c, AsState(&filterState{})))
	t.Cleanup(srv.Close)
	a, b := openTab(t, srv, "/", "g1"), openTab(t, srv, "/", "g1")
	a.send(t, "filter", nil)
	if filter := <-c.ended; filter != "" {
		t.Errorf("the work for %q ended", filter)
	}
	wantIn(t, "the other tab", b.until(t, "rows of new"), "new")
}

type filterState struct {
	Filter string `lvt:"persist,sync"`
	Rows   string
}

// filterController has work without an end for an empty filter.
type filterController struct{ ended chan string }

func (c filterController) Mount(s filterState, ctx *Context) (filterState, error) {
	filter := s.Filter
	Async(ctx, func(ctx context.Context) (string, error) {
		if filter == "" {
			<-ctx.Done()
			c.ended <- filter
		}
		return "rows of " + filter, nil
	}, func(s filterState, rows string, err error) (filterState, error) {
		s.Rows = rows
		return s, err
	})
	return s, nil
}

func (filterController) Filter(s filterState, _ *Context) (filterState, error) {
	s.Filter = "new"
	return s, nil
}

// TestAsyncInMountFails: after a Mount with an error, the data still come for which an earlier
// Mount asked. A refused topic loads the page again.
func TestAsyncInMountFails(t *testing.T) {
	for name, fails := range map[string]error{"error": errors.New("no database"), "refusal": &TopicForbiddenError{Topic: "room/1"}} {
		for _, cause := range []string{"link", "Remount", "tab sync"} {
			t.Run(fmt.Sprintf("%s in a %s", name, cause), func(t *testing.T) {
				var broken atomic.Bool
				gate := make(chan struct{})
				c := &reportController{work: gatedWork(gate)}
				c.mount = func(s reportState, ctx *Context) (reportState, error) {
					if broken.Load() {
						return s, fails
					}
					return s, ctx.Subscribe("reports")
				}
				srv, h := newSlowServer(t, c, WithOpenTopics())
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
				if name == "refusal" {
					tb.wantClosed(t, "the page")
					close(gate)
					return
				}
				if cause == "link" {
					tb.until(t, "no database")
				} else {
					eventually(t, "the second Mount of the tab did not run", func() bool { _, _, mounts := c.count(); return mounts >= 3 })
				}
				broken.Store(false) // a short fault
				close(gate)
				// A tab sync keeps the new field, so the work is too old, and Mount runs again.
				all := tb.until(t, "report ")
				if isFirst := strings.Contains(all, "report 2"); isFirst == (cause == "tab sync") {
					t.Errorf("the data of the first Mount: %v, in %s", isFirst, all)
				}
				tb.send(t, actionFull, nil)
				text := tb.until(t, `"action":"`+actionFull)
				if strings.Contains(text, "pending") || !strings.Contains(text, "report") {
					t.Errorf("the page is %s", text)
				}
			})
		}
	}
}

type reportTenantKey struct{}

// TestAsyncInMountValues: the work has the values of the request, on each way that it starts.
func TestAsyncInMountValues(t *testing.T) {
	gate := make(chan struct{})
	c := &reportController{}
	c.work = func(ctx context.Context, n int, _ string) (string, error) {
		select {
		case <-gate:
		case <-ctx.Done():
		}
		tenant, _ := ctx.Value(reportTenantKey{}).(string)
		return fmt.Sprintf("report %d of %s.", n, tenant), ctx.Err()
	}
	c.mount = func(s reportState, ctx *Context) (reportState, error) {
		if s.Note == "" {
			s.Note = "seen"
		}
		return s, ctx.Subscribe("reports")
	}
	tmpl := Must(New("values", WithParseText(slowTemplate), WithAuthenticator(headerGroupAuth{}), WithOpenTopics()))
	h := tmpl.Handle(c, AsState(&reportState{}))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), reportTenantKey{}, "acme")))
	}))
	t.Cleanup(srv.Close)

	close1 := func() { gate <- struct{}{} }
	go close1()
	_, html := slowGet(t, srv, "/", nil)
	wantIn(t, "a request without a browser", html, "of acme.")
	tb := openTab(t, srv, "/", "g1")
	close1()
	tb.until(t, "of acme.")
	tb.send(t, actionNavigate, nil)
	close1()
	tb.until(t, "of acme.")
	for _, step := range []struct {
		name string
		do   func()
	}{
		{"the rerun after a click", func() { tb.send(t, "add", nil); tb.until(t, "x"); close1() }},
		{"a Mount that does the work itself", func() {
			tb.send(t, "add", nil)
			tb.until(t, "xx")
			started, _, _ := c.count()
			_ = h.Remount("reports")
			eventually(t, "the Mount did not do the work", func() bool { now, _, _ := c.count(); return now > started })
		}},
	} {
		started, _, _ := c.count()
		tb.send(t, actionNavigate, nil)
		tb.until(t, "pending")
		eventually(t, "the link did not start the work", func() bool { now, _, _ := c.count(); return now > started })
		step.do()
		close1()
		wantIn(t, step.name, tb.until(t, "report "), "of acme.")
	}
}

// TestAsyncInMountTemplateError: a template that fails with the new data ends "Loading" too, if
// Mount did the work itself.
func TestAsyncInMountTemplateError(t *testing.T) {
	gate := make(chan struct{})
	c := &reportController{work: gatedWork(gate)}
	srv, _, _ := setupTopicServerH(t, c, AsState(&reportState{}), strings.Replace(slowTemplate, "</body>", `{{if eq .Report "report 2"}}{{index "" 5}}{{end}}</body>`, 1),
		WithAuthenticator(headerGroupAuth{}))
	tb := openTab(t, srv, "/", "g1")
	tb.send(t, "add", nil)
	tb.until(t, "x")
	gate <- struct{}{}
	gate <- struct{}{}
	tb.until(t, `"code":"render"`)
	wantIn(t, "the page without Loading", asText(tb.next(t, "the page without Loading")), `"4":""`, pageErrorText)
	tb.send(t, actionFull, nil)
	if page := tb.until(t, `"action":"`+actionFull); strings.Contains(page, "pending") {
		t.Errorf("the page still says pending: %s", page)
	}
}

// TestAsyncOldResult: a result shows only if the data of the page are those from which the work
// started. Else Mount runs one more time, with the work inside.
func TestAsyncOldResult(t *testing.T) {
	t.Parallel()
	// load opens a page whose work waits for gate, and gives the server.
	load := func(t *testing.T, c *reportController, opts ...Option) (*tab, chan struct{}, LiveHandler) {
		gate := make(chan struct{})
		c.work = gatedWork(gate)
		c.mount = func(s reportState, ctx *Context) (reportState, error) { return s, ctx.Subscribe("reports") }
		srv, h := newSlowServer(t, c, append(opts, WithOpenTopics())...)
		tb := openTab(t, srv, "/", "g1")
		eventually(t, "the work did not start", func() bool { started, _, _ := c.count(); return started == 1 })
		return tb, gate, h
	}
	// rerun expects that the first result does not show, and that the second Mount brings the data.
	rerun := func(t *testing.T, c *reportController, tb *tab, gate chan struct{}) (all string) {
		t.Helper()
		gate <- struct{}{}
		eventually(t, "Mount did not run again", func() bool { started, _, _ := c.count(); return started == 2 })
		tb.send(t, actionFull, nil) // it waits, as during a slow Mount
		gate <- struct{}{}
		all = tb.until(t, "report 2")
		page := tb.until(t, `"action":"`+actionFull)
		if strings.Contains(all, "report 1") || strings.Contains(page, "pending") || !strings.Contains(page, "report 2") {
			t.Errorf("messages %s, page %s", all, page)
		}
		tb.expectNothing(t, "after the second run")
		if started, _, mounts := c.count(); started != 2 || mounts != 2 {
			t.Errorf("%d works of %d Mounts, want 2", started, mounts)
		}
		return all + page
	}
	for name, change := range map[string]func(t *testing.T, tb *tab, h LiveHandler){
		"an action": func(t *testing.T, tb *tab, _ LiveHandler) {
			tb.send(t, "add", nil)
			tb.until(t, "x")
		},
		"an action with an error": func(t *testing.T, tb *tab, _ LiveHandler) {
			tb.send(t, "break", nil)
			tb.until(t, "not saved")
		},
		"a push": func(t *testing.T, tb *tab, h LiveHandler) {
			if err := h.Publish("reports", "add", nil); err != nil {
				t.Fatal(err)
			}
			tb.until(t, "x")
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := &reportController{}
			tb, gate, h := load(t, c)
			change(t, tb, h)
			page := rerun(t, c, tb, gate)
			if name != "an action with an error" && !strings.Contains(page, `"x`) {
				t.Errorf("the change is gone: %s", page)
			}
		})
	}
	t.Run("a click in each run", func(t *testing.T) {
		c := &reportController{}
		tb, gate, _ := load(t, c)
		tb.send(t, "add", nil)
		tb.until(t, "x")
		gate <- struct{}{}
		eventually(t, "Mount did not run again", func() bool { started, _, _ := c.count(); return started == 2 })
		tb.send(t, "add", nil) // it waits, as during a slow Mount
		gate <- struct{}{}
		if all := tb.until(t, "report 2") + tb.until(t, `"xx`); strings.Contains(all, "report 1") {
			t.Errorf("the old result came: %s", all)
		}
		tb.expectNothing(t, "after the second click")
		if started, _, mounts := c.count(); started != 2 || mounts != 2 {
			t.Errorf("%d works of %d Mounts, want 2", started, mounts)
		}
	})
	t.Run("an action that empties the state", func(t *testing.T) {
		c := &reportController{}
		c.apply = func(s reportState, _ *Context, result string, err error) (reportState, error) {
			s.Report, s.Shared = result, result // Shared is in the store
			return s, err
		}
		store := NewMemorySessionStore()
		t.Cleanup(store.Close)
		tb, gate, _ := load(t, c, WithSessionStore(store))
		tb.send(t, "reset", nil)
		tb.until(t, `"action":"reset"`)
		gate <- struct{}{}
		eventually(t, "Mount did not run again", func() bool { started, _, _ := c.count(); return started == 2 })
		if got := string(inStore(t, store, "/").data); strings.Contains(got, "report") {
			t.Errorf("the store has the old data: %s", got)
		}
		gate <- struct{}{}
		if all := tb.until(t, "report 2"); strings.Contains(all, "report 1") {
			t.Errorf("the page has the old data: %s", all)
		}
		eventually(t, "the new data is not in the store", func() bool {
			return strings.Contains(string(inStore(t, store, "/").data), "report 2")
		})
	})
	// The next two are results of an Async that is not of Mount. Each one is the only change.
	t.Run("the result of an Async of OnConnect", func(t *testing.T) {
		gate := make(chan struct{})
		c := readyController{&reportController{work: gatedWork(gate)}, make(chan struct{})}
		srv, _, _ := setupTopicServerH(t, c, AsState(&reportState{}), slowTemplate, WithAuthenticator(headerGroupAuth{}))
		tb := openTab(t, srv, "/", "g1")
		eventually(t, "the work did not start", func() bool { started, _, _ := c.count(); return started == 1 })
		close(c.gate)
		tb.until(t, "connected")
		wantIn(t, "the page", rerun(t, c.reportController, tb, gate), "connected")
	})
	t.Run("the result of an Async of an action from before a link", func(t *testing.T) {
		gate, saved := make(chan struct{}), make(chan struct{})
		c := &reportController{work: gatedWork(gate)}
		srv, _ := newSlowServer(t, c)
		tb := openTab(t, srv, "/", "g1")
		gate <- struct{}{}
		tb.until(t, "report 1")
		c.saved = saved
		tb.send(t, "save", nil)
		tb.send(t, actionNavigate, nil)
		eventually(t, "the link did not start the work", func() bool { started, _, _ := c.count(); return started == 2 })
		close(saved)
		tb.until(t, "saved")
		gate <- struct{}{}
		eventually(t, "Mount did not run again", func() bool { started, _, _ := c.count(); return started == 3 })
		gate <- struct{}{}
		if all := tb.until(t, "report 3"); strings.Contains(all, "report 2") {
			t.Errorf("the result from before the saved row came: %s", all)
		}
		tb.send(t, actionFull, nil)
		wantIn(t, "the page", tb.until(t, `"action":"`+actionFull), "saved", "report 3")
	})
	t.Run("a field error and a flash stay", func(t *testing.T) {
		for action, want := range map[string]string{"fail": "too short", "say": "Saved it"} {
			c := &reportController{}
			tb, gate, _ := load(t, c)
			tb.send(t, action, nil)
			tb.until(t, want)
			wantIn(t, "the page after "+action, rerun(t, c, tb, gate), want)
		}
	})
	t.Run("an action without a method changes nothing", func(t *testing.T) {
		c := &reportController{}
		tb, gate, _ := load(t, c)
		tb.send(t, "nothing", nil)
		tb.until(t, `"action":"nothing"`)
		gate <- struct{}{}
		tb.until(t, "report 1")
		if started, _, _ := c.count(); started != 1 {
			t.Errorf("the work ran %d times, want 1", started)
		}
	})
	t.Run("a run that fails ends Loading", func(t *testing.T) {
		c := &reportController{}
		var broken atomic.Bool
		c.apply = func(s reportState, _ *Context, result string, err error) (reportState, error) {
			if broken.Load() {
				return s, errors.New("no database")
			}
			s.Report = result
			return s, nil
		}
		tb, gate, _ := load(t, c)
		tb.send(t, "add", nil)
		tb.until(t, "x")
		broken.Store(true)
		gate <- struct{}{}
		gate <- struct{}{}
		tb.until(t, "no database")
		tb.send(t, actionFull, nil)
		if page := tb.until(t, `"action":"`+actionFull); strings.Contains(page, "pending") || strings.Contains(page, "report") {
			t.Errorf("the page is %s", page)
		}
	})
	t.Run("Remounts that change the state faster than the work ends", func(t *testing.T) {
		var mounts atomic.Int32
		c := &reportController{work: func(ctx context.Context, n int, _ string) (string, error) {
			select {
			case <-time.After(100 * time.Millisecond):
			case <-ctx.Done():
			}
			return fmt.Sprintf("report %d", n), ctx.Err()
		}}
		c.mount = func(s reportState, ctx *Context) (reportState, error) {
			s.Note = fmt.Sprint("visit ", mounts.Add(1))
			return s, ctx.Subscribe("reports")
		}
		srv, h := newSlowServer(t, c, WithOpenTopics())
		tb := openTab(t, srv, "/", "g1")
		done := make(chan struct{})
		defer close(done)
		go func() {
			for {
				select {
				case <-done:
					return
				case <-time.After(60 * time.Millisecond):
					_ = h.Remount("reports")
				}
			}
		}()
		tb.until(t, "report ")
	})
}

// TestAsyncInMountTabSync: a tab sync that comes while the work runs holds the tab, as a slow
// Mount does. The next click of the tab does not write an old value.
func TestAsyncInMountTabSync(t *testing.T) {
	gate := make(chan struct{})
	c := &reportController{work: gatedWork(gate)}
	srv, _ := newSlowServer(t, c)
	a, b := openTab(t, srv, "/", "g1"), openTab(t, srv, "/", "g1")
	for i := range 3 {
		a.send(t, "add", nil)
		a.until(t, strings.Repeat("x", i+1))
	}
	close(gate)
	b.until(t, "xxx")
	b.send(t, "add", nil)
	b.until(t, "xxxx")
	a.until(t, "xxxx")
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
	t.Parallel()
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

// endingController gives the end of OnConnect.
type endingController struct {
	*reportController
	end func(s reportState, ctx *Context) (reportState, error)
}

func (c endingController) OnConnect(s reportState, ctx *Context) (reportState, error) {
	return c.end(s, ctx)
}

func TestAsyncAndTheEndOfOnConnect(t *testing.T) {
	t.Parallel()
	t.Run("an error starts no work of OnConnect", func(t *testing.T) {
		c := endingController{&reportController{work: quick}, func(s reportState, ctx *Context) (reportState, error) {
			Async(ctx, func(context.Context) (string, error) { t.Error("the work ran"); return "", nil },
				func(s reportState, _ string, _ error) (reportState, error) { return s, nil })
			return s, errors.New("not ready")
		}}
		srv, _, _ := setupTopicServerH(t, c, AsState(&reportState{}), slowTemplate, WithAuthenticator(headerGroupAuth{}))
		tb := openTab(t, srv, "/?q=a", "g1")
		tb.until(t, "report 1 of a") // the work of Mount runs
		tb.expectNothing(t, "after the report")
	})
	t.Run("a sign-out ends the work of Mount", func(t *testing.T) {
		c := endingController{&reportController{work: quick}, (&reportController{}).SignOut}
		srv, _, h := setupTopicServerH(t, c, AsState(&reportState{}), slowTemplate, WithAuthenticator(headerGroupAuth{}))
		(&endServer{h: h.(*liveHandler)}).alone(t.Name())
		tb := openTab(t, srv, "/?q=a", "g1")
		if first := asText(tb.first); strings.Contains(first, "pending") {
			t.Errorf("the first tree is %s", first)
		}
		tb.expectNothing(t, "after the first tree")
	})
}

// TestAsyncInMountTabs: a result that changes a field with sync does not make two tabs run
// Mount in turn forever.
func TestAsyncInMountTabs(t *testing.T) {
	t.Parallel()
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
			"Content-Type": {"application/x-www-form-urlencoded"}, "Accept": {"text/html"}, "Referer": {p.srv.URL + "/?q=other"}, "Sec-Fetch-Dest": {"document"},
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
			{"no JavaScript, and the parameter is lost", "/?q=a", http.Header{"Sec-Fetch-Dest": {"document"}, "Referer": {"https://app.example/?q=a"}}, true},
			{"link to the page itself", "/?q=a", http.Header{"Sec-Fetch-Dest": {"document"}, "Sec-Fetch-User": {"?1"}, "Referer": {"https://app.example/?q=a"}}, false},
			{"browser from a page with a different query", "/?q=a", http.Header{"Sec-Fetch-Dest": {"document"}, "Referer": {"https://app.example/?q=b"}}, false},
			{"browser", "/?q=a", asPage, false},
			{"frame", "/?q=a", http.Header{"Sec-Fetch-Dest": {"iframe"}}, false},
			{"link of the client", "/?q=a", http.Header{"Sec-Fetch-Dest": {"empty"}, pageHeader: {"x"}}, false},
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
					// A cache can give the full page to all, but the one with "Loading" only to browsers.
					if hasVary := strings.Contains(strings.Join(res.Header.Values("Vary"), " "), "Sec-Fetch-Dest, Referer, X-Lvt-Page"); hasVary == tc.waits {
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
		wantIn(t, "a form with an error", body, "report 1 of a", "too short", fullMark)
		if res.StatusCode != http.StatusOK || strings.Contains(body, "noscript") {
			t.Errorf("status %d: %s", res.StatusCode, body)
		}
		if _, body := form(p, "/?q=a", "fail"); !strings.Contains(body, "report 2 of a") {
			t.Errorf("the action of a page with Loading does not have the report: %s", body)
		}
		// The errors of a form do not come back.
		if _, body = slowGet(t, srv, "/?q=a&lvt-wait=1", asPage); strings.Contains(body, "too short") {
			t.Errorf("the reload has the old error: %s", body)
		}
	})

	t.Run("a flash after a form", func(t *testing.T) {
		c := &reportController{work: quick}
		srv, _ := newSlowServer(t, c)
		p := &browserPage{srv: srv, group: "g1"}
		post := func() http.Header {
			res, _ := form(p, "/?q=a", "say")
			if to := res.Header.Get("Location"); res.StatusCode != http.StatusSeeOther || to != "./?q=a" {
				t.Errorf("status %d, Location %q", res.StatusCode, to)
			}
			header := asPage.Clone()
			header.Set("Cookie", flashCookieName+"="+cookieOf(res, flashCookieName))
			return header
		}
		var name string
		first := func(header http.Header) http.Header {
			res, body := slowGet(t, srv, "/?q=a", header)
			if at := regexp.MustCompile(`data-lvt-page="([^"]*~wait)"`).FindStringSubmatch(body); at != nil {
				name = at[1]
			} else {
				t.Errorf("the page with Loading has no mark: %s", body)
			}
			wantIn(t, "the first page", body, "[Loading]", "Saved it", "noscript")
			header = asPage.Clone()
			header.Set("Cookie", flashCookieName+"="+cookieOf(res, flashCookieName))
			return header
		}
		again := first(post())
		res, body := slowGet(t, srv, "/?q=a&lvt-wait=1", again.Clone())
		wantIn(t, "the second page", body, "report", "Saved it")
		if c := cookieOf(res, flashCookieName); c != "" {
			t.Errorf("the browser keeps the flash %q", c)
		}
		if _, body = slowGet(t, srv, "/?q=a&lvt-wait=1", asPage); strings.Contains(body, "Saved it") {
			t.Errorf("the flash comes two times: %s", body)
		}
		// With JavaScript, the first connection of the page shows it and takes the cookie away.
		// The connection of a different tab, and the next one of this page, leave it.
		again = first(post())
		connect := func(token string) (removes bool, first string) {
			ws, res, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/?q=a"+token, http.Header{"Cookie": again["Cookie"], "X-Group": {"g1"}})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = ws.Close() }()
			_, message, err := ws.ReadMessage()
			if err != nil {
				t.Fatal(err)
			}
			return strings.Contains(strings.Join(res.Header.Values("Set-Cookie"), "\n"), flashCookieName+"=; Path=/; Max-Age=0"), string(message)
		}
		removes, tree := connect("&lvt-page=" + name)
		if !removes || !strings.Contains(tree, "Saved it") {
			t.Errorf("the first connection removes the cookie: %v, first tree %s", removes, tree)
		}
		id := regexp.MustCompile(`"page":"([^"]*)"`).FindStringSubmatch(tree)
		if id == nil {
			t.Fatalf("no page in %s", tree)
		}
		if removes, _ := connect(""); removes {
			t.Error("the connection of a page without Loading removes the flash cookie")
		}
		if removes, _ := connect("&lvt-page=" + id[1]); removes {
			t.Error("a later connection of the page removes the flash cookie")
		}
	})

	t.Run("a flash after a form in an app without work", func(t *testing.T) {
		c := &reportController{mount: func(s reportState, _ *Context) (reportState, error) { s.Report = "here"; return s, nil }}
		srv, _ := newSlowServer(t, c)
		res, _ := form(&browserPage{srv: srv, group: "g1"}, "/", "say")
		cookie := flashCookieName + "=" + cookieOf(res, flashCookieName)
		// A different tab connects before the browser loads the next page.
		ws, dialed, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/", http.Header{"Cookie": {cookie}, "X-Group": {"g1"}})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = ws.Close() }()
		if _, _, err := ws.ReadMessage(); err != nil {
			t.Fatal(err)
		}
		if set := dialed.Header.Values("Set-Cookie"); strings.Contains(strings.Join(set, "\n"), flashCookieName+"=") {
			t.Errorf("the connection of a different tab changes the flash cookie: %q", set)
		}
		header := asPage.Clone()
		header.Set("Cookie", cookie)
		_, body := slowGet(t, srv, "/", header)
		wantIn(t, "the next page", body, "Saved it")
	})

	t.Run("the connections of a page with its results", func(t *testing.T) {
		srv, _ := newSlowServer(t, &reportController{work: quick})
		for isFull, header := range map[bool]http.Header{true: {}, false: asPage} {
			_, body := slowGet(t, srv, "/?q=a", header.Clone())
			_, name, _ := strings.Cut(body, `data-lvt-page="`)
			name, _, _ = strings.Cut(name, `"`)
			tb := openTab(t, srv, "/?q=a&lvt-page="+name, "g1")
			first := asText(tb.first)
			if strings.Contains(first, "report") != isFull || strings.Contains(first, "pending") == isFull {
				t.Errorf("page %s with results=%v, and then the first tree: %s", name, isFull, first)
			}
			if !isFull {
				tb.until(t, "report")
			}
			tb.expectNothing(t, "after the result")
			again := asText(openTab(t, srv, fmt.Sprintf("/?q=a&lvt-page=%s", tb.first["page"]), "g1").first)
			if !strings.Contains(again, "report") || strings.Contains(again, "pending") {
				t.Errorf("the next connection of the page: %s", again)
			}
		}
	})

	t.Run("an action over HTTP", func(t *testing.T) {
		c := &reportController{work: quick}
		srv, _ := newSlowServer(t, c, WithWebSocketDisabled())
		p := &browserPage{srv: srv, group: "g1"}
		wantIn(t, "the answer", p.post(t, "/?q=a", "say", "x", "y"), "said with report 1 of a")
	})

	t.Run("an action after work with an error", func(t *testing.T) {
		c := &reportController{work: func(context.Context, int, string) (string, error) { return "", errors.New("no report") }}
		srv, _ := newSlowServer(t, c)
		p := &browserPage{srv: srv, group: "g1"}
		if res, _ := form(p, "/", "add"); res.StatusCode != http.StatusInternalServerError {
			t.Errorf("status %d", res.StatusCode)
		}
		c.mount = func(s reportState, _ *Context) (reportState, error) { s.Report = "here"; return s, nil }
		if _, body := slowGet(t, srv, "/", nil); strings.Contains(body, "x</p>") {
			t.Errorf("the action ran: %s", body)
		}
	})

	t.Run("status and cookies of Mount", func(t *testing.T) {
		for q, want := range map[string]int{"missing": 404, "redirect": 303, "broken": 500, "cookie": 200} {
			c := &reportController{work: quick}
			c.mount = func(s reportState, ctx *Context) (reportState, error) {
				switch s.Q {
				case "missing":
					Async(ctx, func(context.Context) (string, error) { t.Error("work of a page that is missing"); return "", nil }, func(s reportState, _ string, _ error) (reportState, error) { return s, nil })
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
		const failed = "Failed to initialize application state"
		for _, tc := range []struct {
			name   string
			work   func() (string, error)
			apply  func(s reportState, ctx *Context, result string, err error) (reportState, error)
			status int
			page   string
		}{
			{"the work has an error", func() (string, error) { return "", errors.New("no report") }, nil, 500, failed},
			{"apply shows the error", func() (string, error) { return "", errors.New("no report") },
				func(s reportState, _ *Context, _ string, err error) (reportState, error) {
					s.Report = err.Error()
					return s, nil
				}, 200, "[no report]"},
			{"panic in the work", func() (string, error) { panic("boom") }, nil, 500, failed},
			{"the goroutine ends", func() (string, error) { runtime.Goexit(); return "", nil }, nil, 500, failed},
			{"panic in apply", func() (string, error) { return "x", nil },
				func(reportState, *Context, string, error) (reportState, error) { panic("boom") }, 500, failed},
			{"nothing there", func() (string, error) { return "", ErrNotFound }, nil, 404, "404 page not found"},
			{"no right", func() (string, error) { return "", &TopicForbiddenError{Topic: "room/1"} }, nil, 403, "Forbidden"},
			{"redirect", func() (string, error) { return "/other", nil },
				func(s reportState, ctx *Context, to string, _ error) (reportState, error) {
					return s, ctx.Redirect(to, http.StatusSeeOther)
				}, 303, ""},
			{"Async in apply", func() (string, error) { return "x", nil },
				func(s reportState, ctx *Context, result string, _ error) (reportState, error) {
					Async(ctx, func(context.Context) (string, error) { t.Error("the work of apply ran"); return "", nil },
						func(s reportState, _ string, _ error) (reportState, error) { return s, nil })
					s.Report = result
					return s, nil
				}, 200, "[x]"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				logs := captureSlog(t)
				c := &reportController{apply: tc.apply, work: func(context.Context, int, string) (string, error) { return tc.work() }}
				srv, _ := newSlowServer(t, c)
				res, body := slowGet(t, srv, "/", nil)
				if res.StatusCode != tc.status || !strings.Contains(body, tc.page) {
					t.Errorf("status %d, want %d with %q: %s", res.StatusCode, tc.status, tc.page, body)
				}
				if warned := strings.Contains(logs.String(), "are ignored"); warned != (tc.name == "Async in apply") {
					t.Errorf("a warning of an ignored call: %v", warned)
				}
			})
		}
	})

	t.Run("Loading ends in the answer to the JSON request", func(t *testing.T) {
		for name, work := range map[string]func(context.Context, int, string) (string, error){
			"an error": func(context.Context, int, string) (string, error) { return "", errors.New("no report") },
			"a panic":  func(context.Context, int, string) (string, error) { panic("boom") },
		} {
			c := &reportController{work: work, apply: func(s reportState, _ *Context, _ string, err error) (reportState, error) {
				s.Report = "failed: " + err.Error()
				return s, nil
			}}
			srv, _ := newSlowServer(t, c, WithWebSocketDisabled())
			res, body := slowGet(t, srv, "/", http.Header{"Accept": {"application/json"}, "Sec-Fetch-Dest": {"empty"}})
			if res.StatusCode != http.StatusOK || !strings.Contains(body, "failed: ") || strings.Contains(body, "pending") {
				t.Errorf("%s: status %d: %s", name, res.StatusCode, body)
			}
		}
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

// TestAsyncInMountSignOut: the end of the session ends the work of Mount.
func TestAsyncInMountSignOut(t *testing.T) {
	srv, _ := newSlowServer(t, &reportController{work: gatedWork(nil)})
	tb := openTab(t, srv, "/", "g1")
	wantIn(t, "the first tree", asText(tb.first), "pending")
	tb.send(t, "signOut", nil)
	tb.until(t, `"action":"signOut"`)
	tb.send(t, actionFull, nil)
	if text := tb.until(t, `"action":"`+actionFull); strings.Contains(text, "pending") {
		t.Errorf("no work runs, and the page is %s", text)
	}
}

// TestAsyncInMountLeaves: work without an end stops when the robot leaves or a time limit of
// the app ends the request, also for 1,000 pages. As without Async, the error is one of Mount.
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
				if rec.Code != http.StatusInternalServerError {
					t.Errorf("status %d", rec.Code)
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
	t.Run("a limit in the Context", func(t *testing.T) {
		for name, tc := range map[string]struct {
			work   func(context.Context, int, string) (string, error)
			status int
		}{
			"work that obeys it": {endless, http.StatusInternalServerError},
			"work that ignores it": {func(context.Context, int, string) (string, error) {
				time.Sleep(100 * time.Millisecond)
				return "x", nil
			}, http.StatusOK},
		} {
			h := Must(New("slow", WithParseText(slowTemplate))).Handle(&reportController{work: tc.work}, AsState(&reportState{}))
			ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
			defer cancel()
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx))
			if rec.Code != tc.status {
				t.Errorf("%s: status %d, want %d", name, rec.Code, tc.status)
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
	t.Run("the socket closes", func(t *testing.T) {
		c := &reportController{work: endless}
		srv, _ := newSlowServer(t, c)
		tb := openTab(t, srv, "/", "g1")
		eventually(t, "the work did not start", func() bool { started, _, _ := c.count(); return started == 1 })
		_ = tb.ws.Close()
		eventually(t, "the work did not end", func() bool { _, ended, _ := c.count(); return ended == 1 })
	})
}

// TestWithReload: the link is right also with a <base>, and never goes to a different server.
func TestWithReload(t *testing.T) {
	for _, tc := range []struct{ page, address, want string }{
		{`<p>x`, "/shop/report?q=a", `href="?q=a&amp;lvt-wait=1"`},
		{`<head><base href="/"></head><p>x`, "/shop/report?q=a", `href="/./shop/report?q=a&amp;lvt-wait=1"`},
		{`<head><BASE href="/"></head><p>x`, "//evil.example/", `href="/.//evil.example/?lvt-wait=1"`},
	} {
		if page := string(withReload([]byte(tc.page), httptest.NewRequest(http.MethodGet, tc.address, nil))); !strings.Contains(page, tc.want) {
			t.Errorf("%s of %s has no %s", page, tc.address, tc.want)
		}
	}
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

// cookieOf gives the last cookie with this name, as a browser keeps it.
func cookieOf(res *http.Response, name string) (value string) {
	for _, c := range res.Cookies() {
		if c.Name == name {
			value = c.Value
		}
	}
	return value
}

type monthState struct{ Address, Month, Loaded, Report string }

// monthController is the example of "Async in Mount" in the docs.
type monthController struct{ gate chan struct{} }

func (c monthController) Mount(state monthState, ctx *Context) (monthState, error) {
	if asked := ctx.GetString("month"); asked != state.Address {
		state.Address, state.Month = asked, asked
	}
	if state.Loaded != state.Month {
		state.Report = ""
	}
	month := state.Month
	Async(ctx,
		func(context.Context) (string, error) {
			<-c.gate
			return "report of " + month, nil
		},
		func(s monthState, report string, err error) (monthState, error) {
			if err == nil {
				s.Report, s.Loaded = report, month
			}
			return s, err
		},
	)
	return state, nil
}

func (monthController) Pick(s monthState, _ *Context) (monthState, error) {
	s.Month = "feb"
	return s, nil
}

// TestAsyncDocsExample: a value that an action picks during the work stays, also if the address
// has a different one, and its report never shows under the other one.
func TestAsyncDocsExample(t *testing.T) {
	c := monthController{gate: make(chan struct{})}
	tmpl := Must(New("month", WithParseText(`<p>{{.Month}}|{{.Report}}</p>`), WithAuthenticator(headerGroupAuth{})))
	srv := httptest.NewServer(tmpl.Handle(c, AsState(&monthState{})))
	t.Cleanup(srv.Close)
	tb := openTab(t, srv, "/?month=jan", "g1")
	tb.send(t, "pick", nil)
	tb.until(t, "feb")
	c.gate <- struct{}{}
	c.gate <- struct{}{}
	all := tb.until(t, "report of feb")
	tb.send(t, actionFull, nil)
	if page := tb.until(t, `"action":"`+actionFull); strings.Contains(all, "of jan") || !strings.Contains(page, `"feb"`) || !strings.Contains(page, "report of feb") {
		t.Errorf("messages %s, page %s", all, page)
	}
}
