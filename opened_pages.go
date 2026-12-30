package livetemplate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/livetemplate/livetemplate/internal/session"
)

// The stored fields survive a reload, and not a visit to a different page. So a page starts
// fresh if the browser loaded a different one in the meantime, and no open tab shows it.
// Else an old draft comes back, or the next person at this browser sees it. The record of an
// open tab stays, because its next click and its reload need it.
//
// Two servers can share a store, so the store has one more record for each session: the
// page that was loaded last, and the pages with an open tab on each server. The handlers of one
// process with one store value are one server here, see liveHandler.tabsName.

// openedRecord is the data of this record.
type openedRecord struct {
	Last string                        `json:"last"` // a pageID
	Tabs map[string]map[string]tabInfo `json:"tabs,omitempty"`
}

// tabInfo is about the open tabs of one page on one server.
type tabInfo struct {
	At   int64      `json:"at"` // Unix time of the last write
	Open []shownTab `json:"open"`
}

type shownTab struct {
	ID    string   `json:"id,omitempty"` // PageID of its connection
	Login []string `json:"login"`        // see loginHashes
	// Broken is true from a break of the network until the tab connects again.
	Broken bool `json:"broken,omitempty"`
}

const (
	openedSessions = "lvt-open:"
	openedPageName = "open"

	// A server that crashed cannot remove its tabs, so they count for this time only. The
	// hourly cleanup writes the open ones again.
	maxTabAge = 3 * time.Hour

	// brokenTabTime is how long a tab counts as open after its network broke. A load of a
	// different page ends it, because the user can leave a page without a network, and no
	// message tells it.
	brokenTabTime = 30 * time.Second

	maxOpenedTime = 5 * time.Second
)

// openedAt names the record. In memory, it stands in the session itself, which needs less space.
func (h *liveHandler) openedAt(groupID string) (store coreStore, session string) {
	store = coreStore{h.config.SessionStore}
	session = store.session(groupID)
	if !h.sharesStore() {
		return store, session
	}
	return store, store.short(openedSessions + session)
}

// sharesStore is false if no other server can use the store.
func (h *liveHandler) sharesStore() bool {
	_, own := h.config.SessionStore.(*MemorySessionStore)
	return !own
}

// pageOpening is a page load, or a form of a browser without JavaScript, which loads its page
// after the answer.
type pageOpening struct {
	h       *liveHandler
	groupID string
	read    chan struct{} // closed when now is set
	now     openedRecord
	version int64
	err     error
}

// opens starts to read the record, while the caller reads the stored fields.
func (h *liveHandler) opens(ctx context.Context, groupID string) *pageOpening {
	o := &pageOpening{h: h, groupID: groupID, read: make(chan struct{})}
	get := func() {
		defer close(o.read)
		o.now, o.version, o.err = h.readOpened(ctx, groupID)
	}
	if h.sharesStore() {
		go get()
	} else {
		get()
	}
	return o
}

func (h *liveHandler) readOpened(ctx context.Context, groupID string) (now openedRecord, version int64, err error) {
	store, session := h.openedAt(groupID)
	r, err := store.get(ctx, session, openedPageName)
	if err == nil && r.version != 0 {
		_ = json.Unmarshal(r.data, &now) // else it counts as empty, and the next write replaces it
	}
	return now, r.version, err
}

// keeps says if the page still has its stored fields. Without an answer of the store, it does:
// the read of the fields has the same fault then, and the log says it.
func (o *pageOpening) keeps(page string, r *http.Request) bool {
	<-o.read
	return o.err != nil || o.now.Last == "" || o.now.Last == page || o.h.isOpenTab(o.groupID, page, r, o.now.Tabs[page])
}

// done writes that the browser shows page now. The caller calls wait before the answer, so that
// the next page load finds it.
func (o *pageOpening) done(ctx context.Context, page string) (wait func()) {
	<-o.read
	o.h.forgetBroken(o.groupID, page)
	if o.err != nil || o.now.Last == page && !dropBroken(&openedRecord{Tabs: maps.Clone(o.now.Tabs)}, page) {
		return func() {}
	}
	write := func() {
		o.h.changeOpened(ctx, o.groupID, o, func(now *openedRecord) bool {
			changes := dropBroken(now, page) || now.Last != page
			now.Last = page
			return changes
		})
	}
	if !o.h.sharesStore() {
		write()
		return func() {}
	}
	var all sync.WaitGroup
	all.Go(write)
	return all.Wait
}

// dropBroken removes the broken tabs of all pages but this one.
func dropBroken(now *openedRecord, page string) (changes bool) {
	isBroken := func(tab shownTab) bool { return tab.Broken }
	for name, servers := range now.Tabs {
		for server, tabs := range servers {
			if name == page || !slices.ContainsFunc(tabs.Open, isBroken) {
				continue
			}
			tabs.Open = slices.DeleteFunc(slices.Clone(tabs.Open), isBroken)
			servers = maps.Clone(servers)
			servers[server] = tabs
			now.Tabs[name], changes = servers, true
		}
	}
	return changes
}

// forgetBroken does the same with the tabs of this server.
func (h *liveHandler) forgetBroken(groupID, page string) {
	for _, other := range h.process.all() {
		if other != h && !sameStore(h, other) {
			continue
		}
		other.brokenTabs.Range(func(broken, _ any) bool {
			if c := broken.(*session.Connection); c.GroupID == groupID && c.PageName != page {
				other.brokenTabs.Delete(c)
			}
			return true
		})
	}
}

// changeOpened changes the record with do, which returns false if there is nothing to write.
// from is the record as the caller read it, or nil.
func (h *liveHandler) changeOpened(ctx context.Context, groupID string, from *pageOpening, do func(*openedRecord) bool) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), maxOpenedTime)
	defer cancel()
	store, session := h.openedAt(groupID)
	err := errStoreHides
	for range maxStoreTries {
		var now openedRecord
		var version int64
		if from != nil {
			now, version, from = from.now, from.version, nil
			now.Tabs = maps.Clone(now.Tabs)
		} else if now, version, err = h.readOpened(ctx, groupID); err != nil {
			break
		}
		if !do(&now) {
			return
		}
		var data []byte
		if data, err = json.Marshal(now); err != nil {
			break
		}
		var saved bool
		if saved, err = store.set(ctx, session, openedPageName, data, version, newVersion(version)); saved || err != nil {
			break
		}
		err = errStoreHides
	}
	logFailed(slog.LevelWarn, "Failed to store which page is open, so an old page can keep its stored fields", err,
		slog.String("group_id", groupID))
}

// isOpenTab says if a tab with the login of r shows the page. others are the tabs on each server.
func (h *liveHandler) isOpenTab(groupID, page string, r *http.Request, others map[string]tabInfo) bool {
	login := loginHashes(groupID, r)
	covers := func(tab shownTab) bool {
		return !slices.ContainsFunc(tab.Login, func(cookie string) bool { return !slices.Contains(login, cookie) })
	}
	// Only the record knows if a different server loaded a different page after a break.
	inRecord := func(tab shownTab) bool { return tab.Broken && h.sharesStore() }
	if slices.ContainsFunc(slices.DeleteFunc(h.localTabs(groupID, page), inRecord), covers) {
		return true
	}
	for server, tabs := range others {
		if server == h.tabsName {
			tabs.Open = slices.DeleteFunc(slices.Clone(tabs.Open), func(tab shownTab) bool { return !tab.Broken })
		}
		if time.Since(time.Unix(tabs.At, 0)) < maxTabAge && slices.ContainsFunc(tabs.Open, covers) {
			return true
		}
	}
	return false
}

// loginHashes has a hash of each cookie, see loginOf. A tab belongs to the login of a request if
// the request has all its cookies. A new cookie, for example of a consent, changes nothing.
func loginHashes(groupID string, r *http.Request) []string {
	return hashLogin(groupID, loginOf(r))
}

func hashLogin(groupID, login string) []string {
	hashes := []string{}
	for cookie := range strings.SplitSeq(login, ";") {
		sum := sha256.Sum256([]byte(groupID + "\n" + cookie))
		hashes = append(hashes, hex.EncodeToString(sum[:4]))
	}
	return hashes
}

// localTabs gives the tabs that show the page on this server.
func (h *liveHandler) localTabs(groupID, page string) (open []shownTab) {
	h.eachTab(groupID, page, func(_ *liveHandler, c *session.Connection, broken bool) {
		if len(open) < maxTabsOfPage {
			open = append(open, shownTab{c.PageID, hashLogin(groupID, loginOfCookies(c.Cookies)), broken})
		}
	})
	return open
}

// eachTab calls f for each tab that shows the page on this server, also if its network broke.
func (h *liveHandler) eachTab(groupID, page string, f func(of *liveHandler, c *session.Connection, broken bool)) {
	for _, other := range h.process.all() {
		if other != h && !sameStore(h, other) {
			continue
		}
		for _, c := range other.registry.GetByGroup(groupID) {
			if c.PageName == page && !c.HasLeft() && !c.Replaced.Load() {
				f(other, c, false)
			}
		}
		other.brokenTabs.Range(func(broken, _ any) bool {
			if c := broken.(*session.Connection); c.GroupID == groupID && c.PageName == page {
				f(other, c, true)
			}
			return true
		})
	}
}

// tabOpened is called when a tab opened its WebSocket. The server can see the break of the last
// one of this tab much later. It counts no more, else the page is open after the user left it.
func (h *liveHandler) tabOpened(conn *session.Connection) {
	if h.persistable == nil {
		return
	}
	h.eachTab(conn.GroupID, conn.PageName, func(of *liveHandler, c *session.Connection, _ bool) {
		if c != conn && c.PageID != "" && c.PageID == conn.PageID {
			c.Replaced.Store(true)
			of.brokenTabs.Delete(c)
		}
	})
	if h.sharesStore() {
		go h.tabChanged(conn.GroupID, conn.PageName, conn.PageID)
	}
}

// maxTabsOfPage limits the record of a session with many users.
const maxTabsOfPage = 20

func sameStore(a, b *liveHandler) bool {
	return isSame(a.config.SessionStore, b.config.SessionStore)
}

// tabChanged is called after a tab opened or left. It tells the other servers. opened is the
// PageID of a tab that opened here, so a different server has it no more.
func (h *liveHandler) tabChanged(groupID, page, opened string) {
	if h.persistable == nil || !h.sharesStore() {
		return
	}
	h.changeOpened(context.Background(), groupID, nil, func(now *openedRecord) bool {
		old, had := now.Tabs[page][h.tabsName]
		open := h.localTabs(groupID, page)
		isSameTab := func(a, b shownTab) bool {
			return a.ID == b.ID && a.Broken == b.Broken && slices.Equal(a.Login, b.Login)
		}
		isMoved := func(tab shownTab) bool { return opened != "" && tab.ID == opened }
		moved := false
		for server, tabs := range now.Tabs[page] {
			moved = moved || server != h.tabsName && slices.ContainsFunc(tabs.Open, isMoved)
		}
		if !moved && (len(open) == 0 && !had || had && time.Since(time.Unix(old.At, 0)) < maxTabAge/4 && slices.EqualFunc(old.Open, open, isSameTab)) {
			return false
		}
		if now.Tabs == nil {
			now.Tabs = map[string]map[string]tabInfo{}
		}
		servers := map[string]tabInfo{}
		for server, tabs := range now.Tabs[page] {
			tabs.Open = slices.DeleteFunc(slices.Clone(tabs.Open), isMoved)
			servers[server] = tabs
		}
		servers[h.tabsName] = tabInfo{At: time.Now().Unix(), Open: open}
		if len(open) == 0 {
			delete(servers, h.tabsName)
		}
		now.Tabs[page] = servers
		for name, servers := range now.Tabs {
			maps.DeleteFunc(servers, func(_ string, tabs tabInfo) bool { return time.Since(time.Unix(tabs.At, 0)) > maxTabAge })
			if len(servers) == 0 {
				delete(now.Tabs, name)
			}
		}
		return true
	})
}

// tabLeft is called after the WebSocket of a tab closed. broke says that the browser did not
// close it, so it can connect again.
func (h *liveHandler) tabLeft(conn *session.Connection, broke bool) {
	if h.persistable == nil {
		return
	}
	if !broke || conn.Replaced.Load() || conn.ClosedByApp.Load() || h.isShutdown.Load() {
		if h.sharesStore() {
			go h.tabChanged(conn.GroupID, conn.PageName, "")
		}
		return
	}
	h.brokenTabs.Store(conn, nil)
	if h.sharesStore() {
		go h.tabChanged(conn.GroupID, conn.PageName, "")
	}
	time.AfterFunc(brokenTabTime, func() {
		h.brokenTabs.Delete(conn)
		h.tabChanged(conn.GroupID, conn.PageName, "")
	})
}

// refreshTabs writes the open tabs again, see maxTabAge.
func (h *liveHandler) refreshTabs() {
	if h.persistable == nil || !h.sharesStore() {
		return
	}
	pages := map[[2]string]bool{}
	for _, c := range h.registry.GetAll() {
		pages[[2]string{c.GroupID, c.PageName}] = true
	}
	for page := range pages {
		h.tabChanged(page[0], page[1], "")
	}
}

// isLeaving says if the browser closed the WebSocket because the user left the page.
func isLeaving(err error) bool {
	closed := (*WSCloseError)(nil)
	return errors.As(err, &closed) && (closed.Code == WSCloseNormalClosure || closed.Code == WSCloseGoingAway || closed.Code == wsCloseNoStatus)
}
