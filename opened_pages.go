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
// page that was loaded last, and the pages with an open tab on each server.

// openedRecord is the data of this record.
type openedRecord struct {
	Last string                        `json:"last"` // a pageID
	Tabs map[string]map[string]tabInfo `json:"tabs,omitempty"`
}

// tabInfo is about the open tabs of one page on one server.
type tabInfo struct {
	At     int64      `json:"at"`     // Unix time of the last write
	Logins [][]string `json:"logins"` // one for each tab, see loginHashes
}

const (
	openedSessions = "lvt-open:"
	openedPageName = "open"

	// A server that crashed cannot remove its tabs, so they count for this time only. The
	// hourly cleanup writes the open ones again.
	maxTabAge = 3 * time.Hour

	// brokenTabTime is how long a tab counts as open after its network broke.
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
	if o.err != nil || o.now.Last == page {
		return func() {}
	}
	write := func() {
		o.h.changeOpened(ctx, o.groupID, o, func(now *openedRecord) bool {
			changes := now.Last != page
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
	covers := func(tab []string) bool {
		return !slices.ContainsFunc(tab, func(cookie string) bool { return !slices.Contains(login, cookie) })
	}
	if slices.ContainsFunc(h.localTabs(groupID, page), covers) {
		return true
	}
	for server, tabs := range others {
		if server != h.process.name && time.Since(time.Unix(tabs.At, 0)) < maxTabAge && slices.ContainsFunc(tabs.Logins, covers) {
			return true
		}
	}
	return false
}

// loginHashes has a hash of each cookie, see loginOf. A tab belongs to the login of a request if
// the request has all its cookies. A new cookie, for example of a consent, changes nothing.
func loginHashes(groupID string, r *http.Request) []string {
	hashes := []string{}
	for cookie := range strings.SplitSeq(loginOf(r), ";") {
		sum := sha256.Sum256([]byte(groupID + "\n" + cookie))
		hashes = append(hashes, hex.EncodeToString(sum[:4]))
	}
	return hashes
}

// localTabs gives the logins of the tabs that show the page on this server.
func (h *liveHandler) localTabs(groupID, page string) (logins [][]string) {
	add := func(c *session.Connection) {
		if c.PageName == page && c.Request != nil && len(logins) < maxTabsOfPage {
			logins = append(logins, loginHashes(groupID, c.Request))
		}
	}
	for _, other := range h.process.all() {
		if other != h && !sameStore(h, other) {
			continue
		}
		for _, c := range other.registry.GetByGroup(groupID) {
			if !c.HasLeft() {
				add(c)
			}
		}
		other.brokenTabs.Range(func(broken, _ any) bool {
			if c := broken.(*session.Connection); c.GroupID == groupID {
				add(c)
			}
			return true
		})
	}
	return logins
}

// maxTabsOfPage limits the record of a session with many users.
const maxTabsOfPage = 20

func sameStore(a, b *liveHandler) bool {
	return isSame(a.config.SessionStore, b.config.SessionStore)
}

// tabChanged is called after a tab opened or left. It tells the other servers.
func (h *liveHandler) tabChanged(groupID, page string) {
	if h.persistable == nil || !h.sharesStore() {
		return
	}
	h.changeOpened(context.Background(), groupID, nil, func(now *openedRecord) bool {
		old, had := now.Tabs[page][h.process.name]
		logins := h.localTabs(groupID, page)
		if len(logins) == 0 && !had || had && time.Since(time.Unix(old.At, 0)) < maxTabAge/4 && slices.EqualFunc(old.Logins, logins, slices.Equal) {
			return false
		}
		if now.Tabs == nil {
			now.Tabs = map[string]map[string]tabInfo{}
		}
		servers := maps.Clone(now.Tabs[page])
		if servers == nil {
			servers = map[string]tabInfo{}
		}
		servers[h.process.name] = tabInfo{At: time.Now().Unix(), Logins: logins}
		if len(logins) == 0 {
			delete(servers, h.process.name)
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
	if !broke || conn.ClosedByApp.Load() || h.isShutdown.Load() {
		if h.sharesStore() {
			go h.tabChanged(conn.GroupID, conn.PageName)
		}
		return
	}
	h.brokenTabs.Store(conn, nil)
	time.AfterFunc(brokenTabTime, func() {
		h.brokenTabs.Delete(conn)
		h.tabChanged(conn.GroupID, conn.PageName)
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
		h.tabChanged(page[0], page[1])
	}
}

// isLeaving says if the browser closed the WebSocket because the user left the page.
func isLeaving(err error) bool {
	closed := (*WSCloseError)(nil)
	return errors.As(err, &closed) && (closed.Code == WSCloseNormalClosure || closed.Code == WSCloseGoingAway || closed.Code == wsCloseNoStatus)
}
