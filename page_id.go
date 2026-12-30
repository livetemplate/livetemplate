package livetemplate

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	pageParam  = "lvt-page"   // in the address of a WebSocket and of a request for JSON
	pageHeader = "X-Lvt-Page" // in a POST

	// numberHeader has the number of an action in a POST, see keptAnswer. Without showsHeader, it
	// also says: my WebSocket is open, so answer there.
	numberHeader = "X-Lvt-N"

	// showsHeader has the number of the last answer that the page shows, or 0. The client sends
	// it with each POST while it has no WebSocket. If core has a copy of this page, the answer has
	// only the changes from it. Else it has the full page.
	showsHeader = "X-Lvt-Shows"

	// doneHeader is in the answer to a POST with only numberHeader if the action worked. The client needs it if
	// it loses the WebSocket with the update. Else the user believes that it failed.
	doneHeader = "X-Lvt-Done"

	// placeHeader is in the answer to such a POST that has the update. The body is the same
	// message that the WebSocket would get, and the header has its place there.
	placeHeader = "X-Lvt-Place"

	// dialogHeader is in the POST of a form with a file. It says the same as Dialog in a message.
	dialogHeader = "X-Lvt-Dialog"

	// locationHeader is in the answer to a POST of the client whose method redirects to a
	// different page. No fetch loads that page, because the client does it.
	locationHeader = "X-Lvt-Location"

	// addressHeader is in the answer if the page stays but has a new query.
	addressHeader = "X-Lvt-Address"

	// endedHeader is in the answer to a request of a page whose session ended after the page
	// began. Core does nothing for such a request, except that it answers a HEAD.
	endedHeader = "X-Lvt-Ended"

	pageRandomSize = 22

	// fullMark follows the name in a page that has the results of the work of Mount. Its first
	// connection then keeps the page until it has new ones, so "Loading" never comes over data.
	fullMark = "~full"

	// waitMark follows the name in a page that shows "Loading". The client then asks again if the
	// data do not come, and the first connection of the page removes the flash cookie.
	waitMark = "~wait"

	// endMark follows the name, before the other marks and the id, in a page whose Mount ended
	// the session, see mountEnds. The page keeps it, also on a different server.
	endMark = "~end"
)

// pageStamp says in which session a page began, and when. It follows the name of the page as
// "~<hash><time>". If this session ended later, the page can have text of a user who signed out,
// so core serves it no more, also with the login of the next person. The browser can forge the
// stamp, and then it only hurts itself.
type pageStamp struct {
	session string // sessionHash, or "" without a stamp
	at      int64  // Unix time in milliseconds
}

const (
	stampHash = 11 // the size of 8 bytes in base64
	stampSize = 1 + stampHash + 8
)

func (s pageStamp) String() string {
	if s.session == "" {
		return ""
	}
	return "~" + s.session + base64.RawURLEncoding.EncodeToString(binary.BigEndian.AppendUint64(nil, uint64(s.at))[2:])
}

// cutStamp takes a stamp from the start of text, if there is one.
func cutStamp(text string) (stamp pageStamp, rest string) {
	if len(text) < stampSize || text[0] != '~' || !isBase64URL(text[1:stampSize]) {
		return stamp, text
	}
	at, err := base64.RawURLEncoding.DecodeString(text[1+stampHash : stampSize])
	if err != nil {
		return stamp, text
	}
	return pageStamp{strings.Clone(text[1 : 1+stampHash]), int64(binary.BigEndian.Uint64(append([]byte{0, 0}, at...)))}, text[stampSize:]
}

func (h *liveHandler) hashOf(groupID string) string {
	return sessionHash(coreStore{h.config.SessionStore}.session(groupID))
}

// maxMarkTime limits the wait for the mark, because a page without stored fields worked without
// the store before.
const maxMarkTime = time.Second

// isOld says if the session of a page ended after the page began, or in the same millisecond.
// After an error of the store, core serves the page: a short fault must not take the text of
// each user away.
func (h *liveHandler) isOld(ctx context.Context, began pageStamp) (bool, error) {
	if began.session == "" {
		return false, nil
	}
	if _, isMemory := h.config.SessionStore.(*MemorySessionStore); !isMemory { // a timer costs more than its answer
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, maxMarkTime)
		defer cancel()
	}
	mark, err := coreStore{h.config.SessionStore}.markOf(ctx, began.session)
	logFailed(slog.LevelWarn, "Failed to ask the SessionStore if the session of a page ended", err)
	return err == nil && versionTime(mark).UnixMilli() >= began.at, err
}

// isProven says that the session did not end since the page began. EndSession removes the stored
// fields, so fields that are older than the page prove it.
func (c *connState) isProven(h *liveHandler) bool {
	return c.known.origin != 0 && versionTime(c.known.origin).UnixMilli() <= c.token.began.at && c.token.began.session == h.hashOf(c.groupID)
}

// proven tells the browser after a call to h.isOld that the page is younger than its stored
// fields, so that core asks one time for each page, and not for each click over HTTP.
func (c *connState) proven(w http.ResponseWriter) {
	if c.known.origin != 0 {
		page := c.token
		page.began.at = max(page.began.at, versionTime(c.known.origin).UnixMilli())
		w.Header().Set(pageHeader, page.String())
	}
}

// begin gives a page its stamp. A page keeps the one that it has, but not from before a sign-in.
func (c *connState) begin(h *liveHandler, at time.Time) {
	if own := h.hashOf(c.groupID); c.token.began.session != own {
		c.token.began = pageStamp{own, max(at.UnixMilli(), versionTime(c.known.origin).UnixMilli())}
	}
}

func refuseOld(w http.ResponseWriter) {
	w.Header().Set(endedHeader, "1")
	http.Error(w, "The session of this page is over", http.StatusGone)
}

// pageToken says which page of which browser sent a request. Its text is "<name>" or
// "<name>.<id>", with the stamp and the marks after the name. Core writes the name into the page,
// and the id into the first message.
// The browser sends back what it got last.
//
// Nothing of it is a secret, and core trusts nothing of it. A name opens only stored
// fields of the same session group, and an id only finds a page of the same user.
type pageToken struct {
	name   string // the pageID of the path of the page, or "" if the request gave none
	id     string // random, and "" before the first message
	isFull bool   // see fullMark, or the page had a connection before

	isWaiting bool // see waitMark
	hasEnded  bool // see endMark

	began pageStamp
}

func (t pageToken) String() string {
	if t.name == "" {
		return ""
	}
	name := t.name + t.began.String()
	if t.hasEnded {
		name += endMark
	}
	if t.id == "" {
		return name
	}
	return name + "." + t.id
}

// parsePageToken returns an empty token for a text that core did not make for this handler.
func parsePageToken(text, handler, prefix string) pageToken {
	if len(text) < pageIDSize || !isBase64URL(text[:pageIDSize]) || !sameHandler(text, pageID(handler, prefix, "/")) {
		return pageToken{}
	}
	t := pageToken{name: strings.Clone(text[:pageIDSize])} // the text can be a part of a long address
	var rest string
	t.began, rest = cutStamp(text[pageIDSize:])
	rest, t.hasEnded = strings.CutPrefix(rest, endMark)
	if rest == fullMark {
		t.isFull = true
	} else if rest == waitMark {
		t.isWaiting = true
	} else if rest != "" {
		id, ok := strings.CutPrefix(rest, ".")
		if !ok {
			return pageToken{}
		}
		if len(id) == pageRandomSize && isBase64URL(id) {
			t.id, t.isFull = strings.Clone(id), true
		}
	}
	return t
}

func isBase64URL(s string) bool {
	return !strings.ContainsFunc(s, func(c rune) bool {
		return (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '-' && c != '_'
	})
}

// opened returns the token of a page that gets its first message. A page that connects
// again keeps its id.
func (t pageToken) opened() pageToken {
	if t.name != "" && t.id == "" {
		b := make([]byte, 16)
		_, _ = rand.Read(b) // it never returns an error
		t.id = base64.RawURLEncoding.EncodeToString(b)
	}
	return t
}

// stampOf gives the stamp of a token, also of a page of a different handler or path.
func stampOf(text string) (began pageStamp) {
	if len(text) > pageIDSize {
		began, _ = cutStamp(text[pageIDSize:])
	}
	return began
}

// sentNumbers is what a POST says about the action and the page that sent it.
type sentNumbers struct {
	action   uint64 // see numberHeader, or 0
	shows    uint64 // see showsHeader
	hasShows bool   // so the page has no WebSocket, and its client knows the numbers of the answers
}

// takePageToken reads what a request says about its page, and returns the request without
// it. So no code of the app sees it, also not in the address.
func (h *liveHandler) takePageToken(r *http.Request) (_ *http.Request, token pageToken, sent sentNumbers) {
	hasHeader := r.Header[pageHeader] != nil || r.Header[numberHeader] != nil || r.Header[showsHeader] != nil
	hasParam := strings.Contains(r.URL.RawQuery, pageParam+"=") || strings.Contains(r.URL.RawQuery, waitParam+"=")
	if !hasHeader && !hasParam {
		return r, token, sent
	}
	text, began := "", pageStamp{}
	if r.Method == http.MethodPost {
		text = r.Header.Get(pageHeader)
		sent.action, _ = strconv.ParseUint(r.Header.Get(numberHeader), 10, 64)
		var err error
		sent.shows, err = strconv.ParseUint(r.Header.Get(showsHeader), 10, 64)
		sent.hasShows = err == nil
	} else {
		// fetch sends the header again when it follows a redirect. This is a new page, but the
		// browser can keep the text of the old one.
		began = stampOf(r.Header.Get(pageHeader))
	}
	ctx := r.Context()
	if r.Header.Get(pageHeader) != "" {
		if wantsJSON(r) {
			ctx = context.WithValue(ctx, ofClientKey{}, true)
		} else if r.Method == http.MethodGet {
			ctx = context.WithValue(ctx, fetchedKey{}, true)
		}
	}
	query, value := cutParam(r.URL.RawQuery, pageParam)
	query, waits := cutParam(query, waitParam)
	if waits != "" {
		ctx = context.WithValue(ctx, waitKey{}, true)
	}
	r = r.WithContext(ctx) // a copy
	if hasHeader {
		r.Header = maps.Clone(r.Header)
		delete(r.Header, pageHeader)
		delete(r.Header, numberHeader)
		delete(r.Header, showsHeader)
	}
	if hasParam {
		// A page load is a new page, also with an old address.
		if r.Method == http.MethodHead || r.Method == http.MethodGet && (WSIsUpgrade(r) || wantsJSON(r)) {
			text = value
		}
		r.RequestURI = withQuery(r.RequestURI, r.URL.RawQuery, query)
		address := *r.URL
		address.RawQuery = query
		r.URL = &address
	}
	if token = parsePageToken(text, h.config.Template.name, mountPrefix(r)); token.name == "" {
		token.began = began
	}
	return r, token, sent
}

type ofClientKey struct{}

// isOfClient reports whether r is a POST of a client that reads the headers of this file, or
// the GET after a redirect of this POST.
func isOfClient(r *http.Request) bool { return r.Context().Value(ofClientKey{}) != nil }

// addressOf gives the address of a request as the browser sent it, before http.StripPrefix.
func addressOf(r *http.Request) *url.URL {
	if u, err := url.ParseRequestURI(r.RequestURI); err == nil {
		return u
	}
	return r.URL
}

// cutParam takes a parameter out of a query and returns its last value, because the client
// adds its own at the end. A link can have an old one. The other parameters stay as the
// browser sent them.
func cutParam(query, name string) (rest, value string) {
	var kept []string
	for part := range strings.SplitSeq(query, "&") {
		v, ok := strings.CutPrefix(part, name+"=")
		if ok {
			value = v
		} else {
			kept = append(kept, part)
		}
	}
	return strings.Join(kept, "&"), value
}

func withQuery(uri, old, query string) string {
	before, ok := strings.CutSuffix(uri, "?"+old)
	if !ok || query == "" {
		return before
	}
	return before + "?" + query
}

// pageName returns the name of the page of a request: the one that the browser sent, or
// else the one of the path.
func (h *liveHandler) pageName(r *http.Request, token pageToken) string {
	if token.name != "" {
		return token.name
	}
	return pageID(h.config.Template.name, mountPrefix(r), r.URL.Path)
}

// mountPrefix is what http.StripPrefix took off the path of a request, or "".
func mountPrefix(r *http.Request) string {
	sent, _, _ := strings.Cut(r.RequestURI, "?")
	if sent == r.URL.Path || !strings.HasPrefix(sent, "/") {
		return ""
	}
	sent, err := url.PathUnescape(sent)
	prefix, ok := strings.CutSuffix(sent, r.URL.Path)
	if err != nil || !ok {
		return ""
	}
	return prefix
}

// referringPage returns the name of the page with the form that made this request, or "".
// Only a browser without JavaScript needs it. The browser sees the path before
// http.StripPrefix, so what StripPrefix takes off here comes off there too.
func (h *liveHandler) referringPage(r *http.Request) string {
	from, err := url.Parse(r.Referer())
	if err != nil || from.Host == "" || !strings.EqualFold(from.Host, r.Host) {
		return ""
	}
	prefix := mountPrefix(r)
	path, ok := strings.CutPrefix(from.Path, prefix)
	if !ok {
		return ""
	}
	return pageID(h.config.Template.name, prefix, path)
}
