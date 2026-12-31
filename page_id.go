package livetemplate

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"maps"
	"net/http"
	"net/url"
	"strconv"
	"strings"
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

	pageRandomSize = 22

	// fullMark follows the name in a page that has the results of the work of Mount. Its first
	// connection then keeps the page until it has new ones, so "Loading" never comes over data.
	fullMark = "~full"

	// waitMark follows the name in a page that shows "Loading". The client then asks again if the
	// data do not come, and the first connection of the page removes the flash cookie.
	waitMark = "~wait"

	// endMark follows the name in a page whose load ended the session, see connState.mountEnds.
	endMark = "~end"

	// endedHeader is in an answer if the page is not of the person at the browser now, see
	// visitor.refuse, or if the answer ends the session. It names the session that the browser has
	// now, see sessionKey. The client tells its other tabs, and loads the page again.
	endedHeader = "X-Lvt-Ended"
)

// pageToken says which page of which browser sent a request. Its text is "<name>" or
// "<name>.<id>", with the stamp and the marks after the name. Core writes the name into the page,
// and the id into the first message.
// The browser sends back what it got last.
//
// Nothing of it is a secret, and core trusts nothing of it. A name opens only stored
// fields of the same session group, and an id only finds a page of the same user.
type pageToken struct {
	stamp  string // see visitor.stamp
	name   string // the pageID of the path of the page, or "" if the request gave none
	id     string // random, and "" before the first message
	isFull bool   // see fullMark, or the page had a connection before

	isWaiting bool // see waitMark
	hasEnded  bool // see endMark
}

// session is the key of the session in the stamp, or "".
func (t pageToken) session() string { return t.stamp[:max(0, len(t.stamp)-stampHash)] }

// person is the last person of the page, see personOf.
func (t pageToken) person() string { return t.stamp[len(t.session()):] }

func (t pageToken) String() string {
	if t.name == "" {
		return ""
	}
	name := t.name
	if t.stamp != "" {
		name += "!" + t.stamp
	}
	if t.hasEnded {
		name += endMark
	}
	if t.id == "" {
		return name
	}
	return name + "." + t.id
}

// parsePageToken returns an empty token for a text that core did not make. The page of a different
// handler, which an app can have at the same address for a different login, gives only its stamp.
func parsePageToken(text, handler, prefix string) pageToken {
	if len(text) < pageIDSize || !isBase64URL(text[:pageIDSize]) {
		return pageToken{}
	}
	t := pageToken{name: strings.Clone(text[:pageIDSize])} // the text can be a part of a long address
	rest := text[pageIDSize:]
	if stamp, ok := strings.CutPrefix(rest, "!"); ok {
		end := strings.IndexAny(stamp+".", ".~")
		t.stamp, rest = strings.Clone(stamp[:end]), stamp[end:]
	}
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
	if !sameHandler(text, pageID(handler, prefix, "/")) {
		return pageToken{stamp: t.stamp}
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
	text := ""
	if r.Method == http.MethodPost || r.Method == http.MethodHead {
		// Not in a GET, because fetch sends the header again when it follows a redirect.
		text = r.Header.Get(pageHeader)
		sent.action, _ = strconv.ParseUint(r.Header.Get(numberHeader), 10, 64)
		var err error
		sent.shows, err = strconv.ParseUint(r.Header.Get(showsHeader), 10, 64)
		sent.hasShows = err == nil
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
		if r.Method == http.MethodGet && (WSIsUpgrade(r) || wantsJSON(r)) {
			text = value
		}
		r.RequestURI = withQuery(r.RequestURI, r.URL.RawQuery, query)
		address := *r.URL
		address.RawQuery = query
		r.URL = &address
	}
	return r, parsePageToken(text, h.config.Template.name, mountPrefix(r)), sent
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
