package livetemplate

import (
	"bytes"
	"context"
	"html"
	"log/slog"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"sync"

	"github.com/livetemplate/livetemplate/internal/session"
)

// finishWork is for a request whose browser gets no result later, and for a connection of a page
// that can have data already, because "Loading" must not come over them. The work that Mount asked for
// with Async is then a part of Mount: it can do what Mount can, and its error is one of Mount.
func (c *Context) finishWork(state any) (_ any, err error) {
	ops := c.pendingAsyncOps()
	ended := make([]*session.AsyncCompletion, len(ops))
	var all sync.WaitGroup
	for i, work := range ops {
		all.Go(func() {
			runAsyncWork(c.Context, work, func(done *session.AsyncCompletion) { ended[i] = done })
		})
	}
	all.Wait()
	for _, done := range ended {
		if err = c.called("Async", func() (err error) {
			state, err = done.Apply(state, done.Result, done.Err)
			return err
		}); err != nil {
			return state, err
		}
	}
	if dropped := c.pendingAsyncOps(); len(dropped) > 0 { // as on a WebSocket
		slog.Warn(lateCalls[lateAsync]+" calls inside the result of an Async or a Stream are ignored",
			slog.String("component", "live_handler"),
			slog.Int("dropped", len(dropped)))
	}
	return state, nil
}

// mountWork is the work that Mount asked for on a connection. Mount runs again for a link, a
// Remount and a tab sync, and the last Mount decides.
type mountWork struct {
	left    int             // how many results of the work that runs are missing
	ends    <-chan struct{} // of the work that runs
	stop    context.CancelFunc
	waited  bool // the page has no result yet
	next    []asyncContinuation
	answers uint64 // of next
}

// end reports whether the page showed "Loading".
func (m *mountWork) end() (waited bool) {
	if m.left > 0 {
		m.stop()
	}
	waited = m.waited
	*m = mountWork{}
	return waited
}

// mounted takes the work of a Mount that worked. The page is new after a connection and a link.
// If Mount left the state as it was, the work that runs is still right, and the new work waits
// for its end. So a page also gets results if Remounts come faster than the work ends.
func (m *mountWork) mounted(ops []asyncContinuation, answers uint64, isNew bool, before, after any) {
	if isNew || len(ops) == 0 || m.left > 0 && !reflect.DeepEqual(before, after) {
		waited := m.end()
		m.waited = len(ops) > 0 && (isNew || waited)
	}
	m.next, m.answers = ops, answers
}

// took counts a result. It returns false if Mount did not ask for it.
func (m *mountWork) took(done *session.AsyncCompletion) bool {
	if done.Stopped != m.ends {
		return false
	}
	if m.left--; m.left == 0 {
		m.stop()
		m.waited = false
	}
	return true
}

// startMountWork starts the work of the last Mount, if no other work of Mount runs. It comes
// after the update, so that the browser shows its page first.
func (p *livePage) startMountWork() {
	m := &p.page.mount
	if m.left > 0 || len(m.next) == 0 {
		return
	}
	ctx, stop := context.WithCancel(p.asyncContext())
	m.left, m.ends, m.stop = len(m.next), ctx.Done(), stop
	for _, work := range m.next {
		spawnAsyncWork(ctx, p.conn, work, m.answers)
	}
	m.next = nil
}

// waitParam is in the address that a browser without JavaScript loads if the page has work of
// Mount. No code of the app sees it.
const waitParam = "lvt-wait"

type (
	waitKey    struct{}
	fetchedKey struct{}
)

// isFetchedPage reports whether the client asks for the HTML of a page, and then connects to it.
func isFetchedPage(r *http.Request) bool { return r.Context().Value(fetchedKey{}) != nil }

// connectsLater reports whether a page load gets the result of the work of Mount later. A
// browser says that it shows the answer as a page. Its client then connects, or it asks for
// JSON. Each other program gets the page with the results: a robot, curl, or a browser with an
// address that is not secure, which sends no Sec-Fetch-Dest.
func connectsLater(r *http.Request) bool {
	if isFetchedPage(r) {
		return true
	}
	switch r.Header.Get("Sec-Fetch-Dest") {
	case "document", "iframe", "frame", "embed", "object":
		return r.Context().Value(waitKey{}) == nil && !isSamePage(r)
	}
	return false
}

// isSamePage reports whether the browser comes from this address. Something between the browser
// and core can remove waitParam, and a browser without JavaScript would then load the page forever.
func isSamePage(r *http.Request) bool {
	from, err := url.Parse(r.Referer())
	address := addressOf(r)
	return err == nil && from.EscapedPath() == address.EscapedPath() && from.RawQuery == address.RawQuery
}

var (
	// beforePage finds the place after the tag <head>, or where the browser starts a head itself.
	beforePage = regexp.MustCompile(`(?is)^(?:\s|\x{feff}|<!--.*?-->|<(?:!doctype|html|head)\b(?:[^>"']|"[^"]*"|'[^']*')*>)*`)
	baseTag    = regexp.MustCompile(`(?i)<base\b`)
)

// withReload is for a browser without JavaScript: it loads the page again, and the server then
// waits for the work. No Content-Security-Policy stops the tag. A frame can forbid it, so the
// page has a link too. The tag comes before each <base>, but the link does not.
func withReload(page []byte, r *http.Request) []byte {
	address := addressOf(r)
	query := "?" + waitParam + "=1"
	if address.RawQuery != "" {
		query = "?" + address.RawQuery + "&" + waitParam + "=1"
	}
	link := query
	if baseTag.Match(page) {
		link = "/." + address.EscapedPath() + query // two slashes would begin the name of a server
	}
	at := beforePage.FindIndex(page)[1]
	return bytes.Join([][]byte{
		page[:at],
		[]byte(`<noscript><meta name="referrer" content="same-origin"><meta http-equiv="refresh" content="0;url=` + html.EscapeString(query) + `"></noscript>`),
		page[at:],
		[]byte(`<noscript><a href="` + html.EscapeString(link) + `">Load the full page</a></noscript>`),
	}, nil)
}
