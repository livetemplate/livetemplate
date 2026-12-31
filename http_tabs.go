package livetemplate

import (
	"container/list"
	"slices"
	"sync"
	"time"
	"weak"
)

// tabKey names one tab that sends its actions over HTTP. All tabs with one address have the same
// page name, so only the id tells them apart. The key does not hold the handler in memory.
type tabKey struct {
	handler  weak.Pointer[liveHandler]
	owner    browserKey
	name, id string
}

// tabOf is the only code that makes a key. So it also says who owns what core keeps of a tab: a
// request with the id of a tab of somebody else gets the full page of its own user.
func (h *liveHandler) tabOf(token pageToken, groupID, userID string) tabKey {
	return tabKey{weak.Make(h), browserKey{groupID, userID}, token.name, token.id}
}

const (
	// maxTabBytes is for all tabs of the process: about 26,000 tabs with 20 rows, or 1,500 tabs
	// with 1,000 rows.
	maxTabBytes = 64 << 20

	// maxBrowserBytes is what one session group can keep when all tabs together have too much.
	// Without it, one browser with many page names takes the copies of all others away.
	maxBrowserBytes = 4 << 20

	// tabBytes is about what core needs for a tab beside its page.
	tabBytes = 500

	// maxAhead is how much higher than the number of this server a number from a browser can be:
	// 142 years. So no number is too large for JavaScript. A higher one is not from a server.
	maxAhead = 1 << 52

	// numberSpread keeps apart what two servers answer to the same number.
	numberSpread = 1 << 20
)

// httpTabs keeps what the tabs without a WebSocket show, so that an answer has only the changes.
// A copy can go away at each moment. Then the next answer has the full page.
//
// Nobody waits for a copy: a request takes it out and puts it back when the answer is ready. A
// second request at the same moment gets the full page. With a lock around the answer, two
// requests could wait for each other without end, if middleware holds a lock of the app.
type httpTabs struct {
	mu       sync.Mutex
	tabs     map[tabKey]*httpTab
	byAge    list.List // of *httpTab, the newest first
	browsers map[string]*tabsOfBrowser
	ended    list.List // of *keptAnswer, the oldest first
	bytes    int
	order    uint64 // of the last answer to any tab, by the clock of this server

	limit, limitOfBrowser int
}

// tabsOfBrowser has the tabs of one session group.
type tabsOfBrowser struct {
	byAge list.List
	bytes int
}

type httpTab struct {
	key    tabKey
	page   *Page  // what the browser shows after the answer with the number shows, or nil
	shows  uint64 // see page
	newest uint64 // what httpTabs.order was at the newest answer to this tab
	last   uint64 // the highest number that this tab got
	bytes  int    // of all that core keeps of the tab
	used   time.Time

	pageBytes int // of page
	answers   []*keptAnswer
	running   int // of answers

	inAll, inBrowser *list.Element
}

func newHTTPTabs(limit, limitOfBrowser int) *httpTabs {
	return &httpTabs{tabs: map[tabKey]*httpTab{}, browsers: map[string]*tabsOfBrowser{}, limit: limit, limitOfBrowser: limitOfBrowser}
}

// tabsOfProcess is for all handlers, because the memory is of the process.
var tabsOfProcess = newHTTPTabs(maxTabBytes, maxBrowserBytes)

// now gives the order of the last answer, for since in take.
func (s *httpTabs) now() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.order
}

// take gives the number of the next answer, and the page to make it from. The page is nil if core
// has no copy of what the browser shows. took is false if a different answer of this tab went out
// after since. The data of the caller can be older than that answer then.
//
// A page shows an answer only if its number is higher than the one that it shows. That one can be
// from a server whose clock is ahead, or from before a restart. So the number of a tab can be ahead
// of this server, but it never changes the order, which all tabs share.
func (s *httpTabs) take(key tabKey, shows, since uint64) (page *Page, number uint64, took bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var tab *httpTab
	if key.id != "" {
		if tab = s.tab(key); tab.newest > since {
			return nil, 0, false
		}
	}
	// The time, so that the number also goes up after a restart of the server.
	s.order = max(s.order+1, uint64(time.Now().UnixMicro()))
	if tab == nil {
		return nil, s.order, true
	}
	if i := slices.IndexFunc(tab.answers, func(a *keptAnswer) bool { return a.inEnded != nil && a.order == shows && shows != 0 }); i >= 0 {
		s.dropAnswer(tab.answers[i]) // it arrived
	}
	number = max(s.order, tab.last+1)
	if shows >= s.order && shows <= s.order+maxAhead {
		number = max(number, shows+1+s.order%numberSpread)
	}
	if tab.newest, tab.last = s.order, number; tab.page != nil && tab.shows == shows {
		page = tab.page
		s.keep(tab, nil)
	}
	return page, number, true
}

// put keeps the page that the browser has after the answer with the number shows.
func (s *httpTabs) put(key tabKey, page *Page, shows uint64) {
	if key.id == "" || page.copy == nil {
		return
	}
	page.uploads = nil // only the answer needed the files of its request
	s.mu.Lock()
	defer s.mu.Unlock()
	tab := s.tab(key)
	if tab.shows > shows {
		return
	}
	if tab.last == 0 { // the tab went away since take, so nobody knows which answers went out
		tab.newest = s.order
	}
	tab.shows, tab.last = shows, max(tab.last, shows)
	s.keep(tab, page)
	s.shrink(tab)
}

// keep puts page in the place of the page of a tab.
func (s *httpTabs) keep(tab *httpTab, page *Page) {
	if page == tab.page {
		return
	}
	size := 0
	if page != nil {
		size = page.bytes()
	}
	s.resize(tab, size-tab.pageBytes)
	tab.page, tab.pageBytes = page, size
}

// shrink makes room after tab got larger. A tab stays while its action runs.
func (s *httpTabs) shrink(tab *httpTab) {
	for s.bytes > s.limit {
		from := &s.byAge
		if own := s.browsers[tab.key.owner.groupID]; own != nil && own.bytes > s.limitOfBrowser {
			from = &own.byAge
		}
		oldest := from.Back()
		for oldest != nil && oldest.Value.(*httpTab).running > 0 {
			oldest = oldest.Prev()
		}
		if oldest == nil {
			return
		}
		s.forget(oldest.Value.(*httpTab))
	}
}

// tab finds a tab or makes it, and it is the newest one then.
func (s *httpTabs) tab(key tabKey) *httpTab {
	tab := s.tabs[key]
	if tab == nil {
		own := s.browsers[key.owner.groupID]
		if own == nil {
			own = &tabsOfBrowser{}
			s.browsers[key.owner.groupID] = own
		}
		tab = &httpTab{key: key}
		s.tabs[key], tab.inAll, tab.inBrowser = tab, s.byAge.PushFront(tab), own.byAge.PushFront(tab)
		s.resize(tab, tabBytes)
	}
	s.byAge.MoveToFront(tab.inAll)
	s.browsers[key.owner.groupID].byAge.MoveToFront(tab.inBrowser)
	tab.used = time.Now()
	return tab
}

// resize counts more bytes for a tab, or less.
func (s *httpTabs) resize(tab *httpTab, more int) {
	tab.bytes += more
	s.bytes += more
	s.browsers[tab.key.owner.groupID].bytes += more
}

// tidy removes a tab of which core keeps nothing.
func (s *httpTabs) tidy(tab *httpTab) {
	if tab.page != nil || len(tab.answers) > 0 || s.tabs[tab.key] != tab {
		return
	}
	s.resize(tab, -tab.bytes)
	own := s.browsers[tab.key.owner.groupID]
	delete(s.tabs, tab.key)
	s.byAge.Remove(tab.inAll)
	own.byAge.Remove(tab.inBrowser)
	if own.byAge.Len() == 0 {
		delete(s.browsers, tab.key.owner.groupID)
	}
}

// forget frees what core keeps of a tab, without the answers of actions that still run.
func (s *httpTabs) forget(tab *httpTab) {
	for _, a := range slices.Clone(tab.answers) {
		if a.inEnded != nil {
			s.dropAnswer(a)
		}
	}
	s.keep(tab, nil)
	s.tidy(tab)
}

// dropPage forgets what a tab shows, because a WebSocket now has its page.
func (s *httpTabs) dropPage(key tabKey) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if tab := s.tabs[key]; tab != nil {
		s.keep(tab, nil)
		s.tidy(tab)
	}
}

// dropSession forgets the tabs of a session group.
func (s *httpTabs) dropSession(h *liveHandler, groupID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if own := s.browsers[groupID]; own != nil {
		s.dropAll(&own.byAge, func(tab *httpTab) bool { return tab.key.handler == weak.Make(h) })
	}
}

// dropOld forgets the tabs of h for which isOld returns true.
func (s *httpTabs) dropOld(h *liveHandler, isOld func(*httpTab) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dropAll(&s.byAge, func(tab *httpTab) bool { return tab.key.handler == weak.Make(h) && isOld(tab) })
}

func (s *httpTabs) dropAll(tabs *list.List, goes func(*httpTab) bool) {
	for e := tabs.Front(); e != nil; {
		tab := e.Value.(*httpTab)
		e = e.Next()
		if goes(tab) {
			s.forget(tab)
		}
	}
}

// groupsOf gives the session groups that have a tab of h.
func (s *httpTabs) groupsOf(h *liveHandler) (groups []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	seen := map[string]bool{}
	for key := range s.tabs {
		if group := key.owner.groupID; key.handler == weak.Make(h) && !seen[group] {
			seen[group] = true
			groups = append(groups, group)
		}
	}
	return groups
}

// bytes is about the memory of what the page keeps. The static HTML is of the template, so it
// does not count.
func (p *Page) bytes() int {
	n := 200 + p.copy.Size()
	if p.title != nil {
		n += 16 + len(*p.title)
	}
	for _, attributes := range p.tags {
		n += 100
		for name, value := range attributes {
			n += 50 + len(name) + len(value)
		}
	}
	return n
}
