package livetemplate

import (
	"bytes"
	"cmp"
	"container/list"
	"hash/maphash"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"time"
)

// keptAnswer is the answer to an action over HTTP that has a number. If a connection closes
// without an answer, for example after the WriteTimeout of the server, Chrome sends the same
// request again by itself. The method must not run again then, but the page needs its answer.
//
// Core keeps the bytes. A new Mount could not make them again: it knows no error, no flash and no
// field without a tag of the first run.
type keptAnswer struct {
	number  uint64 // of the action
	address string // because a redirect with status 307 sends the same number to a different one
	login   uint64 // the cookies of the request: a different person can use the browser now

	waiting atomic.Int32  // the requests that wait for the first one
	ended   chan struct{} // closed at the end of the first request; the fields below stay then
	final   bool          // the method ran, so it must not run again
	order   uint64        // see send.UpdateResponse.Order, or 0
	next    string        // after a redirect with status 307 or 308: the browser sends the number there again

	status int // 0 says that the method ended with http.ErrAbortHandler
	header []headerChange
	body   []byte

	size    int
	at      time.Time
	tab     *httpTab
	inEnded *list.Element // nil while the action runs
}

var loginSeed = maphash.MakeSeed()

const (
	maxKeptAnswers = 32          // of one tab
	keptAnswerTime = time.Minute // Chrome sends the request again at once
	answerBytes    = 450         // what an answer needs beside its texts
)

// headerChange is what core did with a header after it took the request.
type headerChange struct {
	name   string
	values []string
	adds   bool // to the values from before
}

// answerCopy writes to the first request and copies the answer. It has Unwrap for
// http.ResponseController.
type answerCopy struct {
	http.ResponseWriter
	kept    *keptAnswer
	address *url.URL
	before  http.Header
}

func (c *answerCopy) Unwrap() http.ResponseWriter { return c.ResponseWriter }

func (c *answerCopy) WriteHeader(status int) {
	if c.kept.status == 0 && status >= http.StatusOK {
		c.kept.status = status
		for name, values := range c.Header() {
			if old := c.before[name]; !slices.Equal(old, values) {
				change := headerChange{name: name, values: values}
				if len(old) > 0 && len(old) < len(values) && slices.Equal(old, values[:len(old)]) {
					change.values, change.adds = change.values[len(old):], true
				}
				c.kept.header = append(c.kept.header, change)
			}
		}
		if status == http.StatusTemporaryRedirect || status == http.StatusPermanentRedirect {
			if to, err := c.address.Parse(c.Header().Get("Location")); err == nil {
				c.kept.next = to.String()
			}
		}
	}
	c.ResponseWriter.WriteHeader(status)
}

func (c *answerCopy) Write(b []byte) (int, error) {
	if c.kept.status == 0 {
		c.WriteHeader(http.StatusOK)
	}
	c.kept.body = append(c.kept.body, b...)
	return c.ResponseWriter.Write(b)
}

// end keeps the answer, also after a panic and after runtime.Goexit. It is for defer.
func (c *answerCopy) end() {
	fault := recover()
	if fault != nil && fault != http.ErrAbortHandler && c.kept.status == 0 { // a fault of core, see ServeHTTP
		c.kept.status, c.kept.body = http.StatusInternalServerError, []byte(errPanicked.Error())
	}
	tabsOfProcess.endAnswer(c.kept)
	if fault != nil {
		panic(fault)
	}
}

// send answers a request that the browser sent again.
func (a *keptAnswer) send(w http.ResponseWriter) {
	if a.status == 0 {
		panic(http.ErrAbortHandler)
	}
	for _, change := range a.header {
		if !change.adds {
			w.Header().Del(change.name)
		}
		for _, value := range change.values {
			w.Header().Add(change.name, value)
		}
	}
	w.WriteHeader(a.status)
	if len(a.body) > 0 {
		_, _ = w.Write(a.body)
	}
}

func (a *keptAnswer) bytes() int {
	n := answerBytes + len(a.address) + cap(a.body)
	for _, change := range a.header {
		n += 60 + len(change.name)
		for _, value := range change.values {
			n += 16 + len(value)
		}
	}
	return n
}

// firstRequest gives the writer of an action with a number that did not run yet. If it ran, or runs
// now, firstRequest answers the request and returns nil.
func (h *liveHandler) firstRequest(w http.ResponseWriter, r *http.Request, key tabKey, number uint64) *answerCopy {
	login := loginIn(r)
	address := addressOf(r)
	for {
		kept, isFirst := tabsOfProcess.beginAnswer(key, number, address.String(), login)
		if isFirst {
			return &answerCopy{ResponseWriter: w, kept: kept, address: address, before: maps.Clone(w.Header())}
		}
		readSmall(r)
		limitTime(w, r, false)
		kept.waiting.Add(1)
		select {
		case <-kept.ended:
		case <-r.Context().Done():
		}
		kept.waiting.Add(-1)
		if r.Context().Err() != nil {
			return nil
		}
		limitTime(w, r, true)
		if server, _ := r.Context().Value(http.ServerContextKey).(*http.Server); server != nil && server.ReadTimeout > 0 {
			_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(server.ReadTimeout))
		}
		if kept.final {
			kept.send(w)
			return nil
		}
	}
}

// sendAgain answers a request that the browser repeats, if the first one ended the session, as a
// sign-out does. The browser did not get the new cookies, so the request is of the old session.
func (h *liveHandler) sendAgain(w http.ResponseWriter, r *http.Request, token pageToken, sent sentNumbers) bool {
	name := sessionNameOf(r)
	if sent.action == 0 || token.id == "" || r.Method != http.MethodPost || !h.process.isOver(sessionKey(name)) {
		return false
	}
	v, err := h.visitorOf(r)
	if err != nil {
		return false
	}
	v.name, v.session = name, browserSession{h.process, sessionKey(name)}
	kept := tabsOfProcess.answerOf(h.tabOf(token, v), sent.action, addressOf(r).String(), loginIn(r))
	if kept == nil {
		return false
	}
	kept.send(w)
	return true
}

// answerOf gives an answer that is ready, or nil.
func (s *httpTabs) answerOf(key tabKey, number uint64, address string, login uint64) *keptAnswer {
	s.mu.Lock()
	defer s.mu.Unlock()
	if tab := s.tabs[key]; tab != nil {
		if a := tab.answer(number, address, login); a != nil && a.inEnded != nil {
			return a
		}
	}
	return nil
}

func (tab *httpTab) answer(number uint64, address string, login uint64) *keptAnswer {
	for _, kept := range tab.answers {
		if kept.number == number && kept.address == address && kept.login == login {
			return kept
		}
	}
	return nil
}

// loginIn is a hash of the cookies. A request that the browser repeats has the same bytes.
func loginIn(r *http.Request) uint64 {
	return maphash.Comparable(loginSeed, strings.Join(r.Header["Cookie"], ";"))
}

// readSmall reads a small body now. Only after the end of the body can net/http see that a browser
// goes away.
func readSmall(r *http.Request) {
	const small = 64 << 10
	if r.ContentLength < 0 || r.ContentLength > small {
		return
	}
	data, err := io.ReadAll(r.Body)
	r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(data), endReader{err}))
}

// endReader gives the end of a body that core read before.
type endReader struct{ err error }

func (r endReader) Read([]byte) (int, error) { return 0, cmp.Or(r.err, io.EOF) }

// beginAnswer finds the answer with this number, or says that this request is the first one.
func (s *httpTabs) beginAnswer(key tabKey, number uint64, address string, login uint64) (kept *keptAnswer, isFirst bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dropOldAnswers()
	tab := s.tab(key)
	if kept := tab.answer(number, address, login); kept != nil {
		return kept, false
	}
	if len(tab.answers) >= maxKeptAnswers {
		if i := slices.IndexFunc(tab.answers, func(a *keptAnswer) bool { return a.inEnded != nil }); i >= 0 {
			s.dropAnswer(tab.answers[i])
		}
	}
	kept = &keptAnswer{number: number, address: address, login: login, ended: make(chan struct{}), tab: tab}
	tab.answers = append(tab.answers, kept)
	tab.running++
	s.resizeAnswer(kept)
	s.shrink(tab)
	return kept, true
}

// endAnswer lets the requests that wait go on. If the method did not run, one of them runs it.
func (s *httpTabs) endAnswer(a *keptAnswer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer close(a.ended)
	tab := a.tab
	tab.running--
	a.at, a.inEnded = time.Now(), s.ended.PushBack(a)
	// After a redirect with status 307 or 308, the action runs again at the new address. If this is
	// its own address, a request that the browser repeats is the same as this next one. So it runs
	// the next step.
	for _, other := range slices.Clone(tab.answers) {
		if other.number == a.number && other.address == a.next && other.inEnded != nil {
			s.dropAnswer(other)
		}
	}
	if a.inEnded != nil && a.final {
		s.resizeAnswer(a)
	} else if a.inEnded != nil {
		s.dropAnswer(a)
	}
	s.tidy(tab)
	s.shrink(tab)
}

func (s *httpTabs) resizeAnswer(a *keptAnswer) {
	size := a.bytes()
	s.resize(a.tab, size-a.size)
	a.size = size
}

// dropOldAnswers frees the answers that no browser can need any more.
func (s *httpTabs) dropOldAnswers() {
	for e := s.ended.Front(); e != nil && time.Since(e.Value.(*keptAnswer).at) > keptAnswerTime; e = s.ended.Front() {
		s.dropAnswer(e.Value.(*keptAnswer))
	}
}

func (s *httpTabs) dropAnswer(a *keptAnswer) {
	s.ended.Remove(a.inEnded)
	a.inEnded = nil
	s.resize(a.tab, -a.size)
	a.tab.answers = slices.DeleteFunc(a.tab.answers, func(other *keptAnswer) bool { return other == a })
	s.tidy(a.tab)
}
