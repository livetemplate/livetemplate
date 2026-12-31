package livetemplate

import (
	"errors"
	"fmt"
	"html"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"strings"

	"github.com/livetemplate/livetemplate/internal/jsonutil"
)

// Redirect opens a different page in the browser.
//
// The target may be an absolute-path reference ("/dashboard") or a relative
// reference — including a bare segment ("dashboard"), dot forms (".", "./settings",
// "../list"), and the empty string. Relative references are emitted
// as-is in the Location header so the browser resolves them against its own
// (un-stripped) request URL — this lets a recipe mounted behind
// http.StripPrefix redirect back to its own mount without knowing the prefix.
// The empty string means "reload self": Redirect("", http.StatusSeeOther) is
// the canonical POST-Redirect-GET target for a recipe's own mount. This assumes
// a trailing-slash mount — the canonical http.StripPrefix("/apps/login/", …)
// pattern — because "" resolves to "./", the current directory. An exact-match
// mount without a trailing slash (http.StripPrefix("/apps/login", …) serving
// /apps/login) would resolve "./" to the parent path; mount with a trailing
// slash to use the reload-self form.
//
// Redirect only notes the address, and core sends it after the method. So a cookie or a
// flash that the method sets later arrives too, and the last call wins. The browser also opens
// the page if the method returns an error or panics. The answer has no update of this page, so
// each Async and Stream of the method is ignored.
//
// If url has the path of the same page and the page has a WebSocket, no page loads. Core runs Mount
// as for a new page load, and the browser shows the new data and the new address.
//
// It works on both transports: in an action, in the result of an Async or a Stream with the ctx
// of its method, in a push, in Mount and in OnConnect. A page that opens then never shows. If a
// push, a Stream or a Remount fails, no page opens. code counts only for a page load and for a
// form without JavaScript.
//
// In the Mount before an action over HTTP it returns ErrNoHTTPContext. Return this error: core
// then refuses the action, and the browser loads url. If Mount returns no error, the action runs.
// In a guard, return an error too, else the action runs before the page opens.
//
// Returns ErrInvalidRedirectCode if code is not 3xx.
// Returns ErrInvalidRedirectURL if the target carries a scheme or host, or is a
// protocol-relative URL (open-redirect guards — see isValidRedirectURL).
func (c *Context) Redirect(url string, code int) error {
	if code < 300 || code >= 400 {
		return ErrInvalidRedirectCode
	}
	url = strings.Trim(url, " ") // as a browser does, and net/http with a header
	if !isValidRedirectURL(url) {
		return ErrInvalidRedirectURL
	}
	return c.open(&redirect{url: url, code: code})
}

// RedirectExternal opens a page of a different site, for example to pay or to sign in there. It
// works in the same places as Redirect, and the last call of the two wins. The status is 303.
//
// url must have http or https and a host, else RedirectExternal returns ErrInvalidRedirectURL.
// Never take url from a form or from the address of the page without a check. Else a person can
// send a link to your app that opens any site.
//
// A flash does not go along, because the other site cannot show it.
func (c *Context) RedirectExternal(url string) error {
	if !isExternalURL(url) {
		return ErrInvalidRedirectURL
	}
	return c.open(&redirect{url: url, code: http.StatusSeeOther, external: true})
}

func isExternalURL(text string) bool {
	u, err := url.Parse(text)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != ""
}

// open notes the address for the handler.
func (c *Context) open(to *redirect) error {
	hasHandler := c.shared != nil && c.shared.hasHandler
	if !hasHandler && !c.IsHTTP() {
		return ErrNoHTTPContext
	}
	if !hasHandler { // as in a test of the app
		to.answer(c.w, c.r, c.flashSetter, true)
		return nil
	}
	c.shared.to = to
	if c.shared.beforeAction {
		return ErrNoHTTPContext
	}
	return nil
}

// redirect is an address that the browser opens after a method.
type redirect struct {
	url      string
	code     int  // only for a browser that core answers with a real redirect
	loads    bool // the browser loads the page, also if the address is the one that it has
	replaces bool // Mount or OnConnect asked for it, so Back must not open this page again
	external bool // see RedirectExternal
}

// isOwn reports whether the address has the path of the request r.
func (to *redirect) isOwn(r *http.Request) (address *url.URL, ok bool) {
	if to.external {
		return nil, false
	}
	at := addressOf(r)
	address, err := at.Parse(to.text(r))
	// The text of a path that starts with "//" has a different host.
	return address, err == nil && address.Path == at.Path && !strings.HasPrefix(at.Path, "//")
}

// isForClient reports whether the client gets the address in a message. A fetch follows a
// redirect with status 303 by itself, and so uses up the flash before the browser shows the new
// page. The statuses 307 and 308 say that the browser sends the form again, so they stay a real
// redirect.
func (to *redirect) isForClient(r *http.Request) bool {
	return to.code >= http.StatusMovedPermanently && to.code <= http.StatusSeeOther && isOfClient(r)
}

// text is the address as the browser finds it from the one of r. "" means "reload self". An empty
// Location breaks clients, so it becomes "./<last-segment>".
func (to *redirect) text(r *http.Request) string {
	if to.url == "" {
		return relativeSelfReference(r)
	}
	return hexEscapeNonASCII(to.url)
}

// answer is the one place that writes a redirect as the answer to a request. flash can be nil.
// worked says that the method did its work.
func (to *redirect) answer(w http.ResponseWriter, r *http.Request, flash FlashSetter, worked bool) {
	if flash != nil && !to.external {
		setFlashCookie(w, flash.getFlashValues())
	}
	// At its own path, the client gets the page that the user has, so the text in other forms stays.
	if _, own := to.isOwn(r); to.isForClient(r) && (to.loads || !own) {
		to.sendAddress(w, to.text(r), worked)
	} else if strings.HasPrefix(to.url, "/") {
		// Absolute-path target: unchanged behaviour. http.Redirect does not
		// resolve absolute paths, so the stripped request path is irrelevant.
		http.Redirect(w, r, to.url, to.code)
	} else {
		// Relative target: emit the reference RAW so the client resolves it
		// against its effective (un-stripped) request URI. http.Redirect would
		// resolve it server-side against the http.StripPrefix-stripped path —
		// the bug we're avoiding.
		writeRelativeRedirect(w, r, to.text(r), to.code)
	}
}

// sendAddress tells the client which page to load. The body has it too, because a proxy can
// remove a header that it does not know.
func (to *redirect) sendAddress(w http.ResponseWriter, address string, worked bool) {
	w.Header().Set(locationHeader, address)
	if worked {
		w.Header().Set(doneHeader, "1")
	}
	startJSON(w)
	body, _ := jsonutil.API.Marshal(redirectBody{Location: address, Done: worked, Replace: to.replaces, External: to.external})
	if _, err := w.Write(body); err != nil {
		slog.Warn("Failed to write redirect body", slog.String("component", "context"), slog.Any("error", err))
	}
}

// redirectBody is a redirect for the client, on both transports.
type redirectBody struct {
	Location string `json:"location"` // the client looks for it at the start
	Done     bool   `json:"done"`     // the method worked
	// Answers is the number of the action. Only a message of a WebSocket has it, and not one of
	// a push.
	Answers uint64 `json:"answers,omitempty"`
	// Flash is the value of the cookie for the next page. Only a message of a WebSocket has it,
	// because over HTTP the answer sets the cookie itself.
	Flash string `json:"flash,omitempty"`
	// Replace says that Mount or OnConnect redirects. Back must not open this page again.
	Replace bool `json:"replace,omitempty"`
	// External says that the address is of a different site. The client opens an address of a
	// different site only with it.
	External bool `json:"external,omitempty"`
}

// ownAddress is the address of the page as a browser finds it from there. The browser loads it.
func (p *livePage) ownAddress() *redirect {
	address := relativeSelfReference(p.request)
	if query := p.request.URL.RawQuery; query != "" {
		address += "?" + query
	}
	return &redirect{url: address, code: http.StatusSeeOther, loads: true}
}

// answerRedirect answers the request of an action whose method redirects. A page with a WebSocket
// stays if it opens its own path.
func (p *livePage) answerRedirect(t *turn, res *outcome) {
	res.dropEvents(t)
	if _, own := res.to.isOwn(p.request); !own || p.socket() == nil {
		p.dropWork(t, res)
	}
	res.to.answer(p.w, p.request, p.connState, res.worked())
	if t.tr != nil {
		msg, _ := jsonutil.API.Marshal(redirectBody{Location: res.to.text(p.request), Done: res.worked(), Replace: res.to.replaces, External: res.to.external})
		t.tr.opens(msg, "http", nil)
		t.tr.finishLater()
	}
}

// sendRedirect sends the message of a redirect over the WebSocket. It has no place, because it is
// no message for the page, see send.UpdateResponse.Place. Only the flash of
// this turn goes along, because the page also keeps an old flash that nobody cleared.
func (p *livePage) sendRedirect(t *turn, res *outcome) error {
	body := redirectBody{Location: res.to.text(p.asked()), Done: res.worked(), Answers: t.msg.N, Replace: res.to.replaces, External: res.to.external}
	if !res.to.external {
		body.Flash = flashText(p.takeFlash())
	}
	msg, err := jsonutil.API.Marshal(body)
	if err != nil {
		return err
	}
	if t.rules().reply {
		err = p.conn.Reply(WSTextMessage, msg)
	} else {
		err = p.conn.Send(WSTextMessage, msg)
	}
	t.tr.opens(msg, "websocket", err)
	return err
}

// asked is the request of the page. The end of an upload has no request of its own.
func (p *livePage) asked() *http.Request {
	if p.request != nil {
		return p.request
	}
	return p.opened.get()
}

// redirect sends the browser away from a page that did not show yet, and ends the connection. The
// client opens the address and does not connect again.
func (s *socket) redirect(to *redirect, worked bool) {
	to.replaces = true
	res := outcome{to: to}
	if !worked {
		res.err = errPanicked // any error
	}
	if err := s.live.sendRedirect(&turn{cause: causeLink}, &res); err != nil {
		slog.Debug("the redirect of a new connection did not go out", slog.String("component", "live_handler"), slog.Any("error", err))
	}
	closeByServer(s.connection, WSCloseNormalClosure, "redirect")
	for range s.messages { //nolint:revive // the network can drop the message if nobody reads
	}
}

// dropWork is for a redirect to a different page. No page shows what the method asked for.
func (p *livePage) dropWork(t *turn, res *outcome) {
	if n := len(res.async) + len(res.streams); n > 0 {
		slog.Warn("Async() and Stream() calls beside a redirect are ignored, because the page goes away",
			t.attrs(slog.Int("dropped", n))...)
	}
	res.async, res.streams = nil, nil
}

// answerRedirect answers a request whose Mount redirects. It returns false if Mount did not, or
// if an action follows and Mount did not return the error of Redirect.
func (q *pageRequest) answerRedirect(ctx *Context, err error) bool {
	to := ctx.shared.to
	if to == nil || ctx.shared.beforeAction && !errors.Is(err, ErrNoHTTPContext) {
		return false
	}
	if to.replaces = true; ctx.shared.beforeAction { // with a different status, the browser could send the action to this page
		to.code = http.StatusSeeOther
	}
	to.answer(q.w, q.r, ctx.flashSetter, err == nil)
	return true
}

// relativeSelfReference returns "./<last-segment>", a relative reference a
// browser resolves back to the request's own URL under a trailing-slash mount —
// the StripPrefix-safe "reload self" target for a handler that cannot see the
// prefix http.StripPrefix removed from r.URL.Path. Under an exact-match mount
// without a trailing slash a browser resolves "./" to the parent path; see
// Context.Redirect's doc for that caveat.
func relativeSelfReference(r *http.Request) string {
	_, last := path.Split(r.URL.EscapedPath())
	return "./" + last
}

// writeRelativeRedirect emits target RAW in the Location header so the client
// resolves it against its effective (un-stripped) request URI — http.Redirect
// would instead resolve it server-side against the http.StripPrefix-stripped
// path, the bug this avoids. It mirrors http.Redirect's method-aware tail.
func writeRelativeRedirect(w http.ResponseWriter, r *http.Request, target string, code int) {
	h := w.Header()
	_, hadCT := h["Content-Type"]
	h.Set("Location", hexEscapeNonASCII(target))
	if !hadCT && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
		h.Set("Content-Type", "text/html; charset=utf-8")
	}
	w.WriteHeader(code)
	if !hadCT && r.Method == http.MethodGet {
		if _, err := fmt.Fprintf(w, "<a href=\"%s\">%s</a>.\n", html.EscapeString(target), http.StatusText(code)); err != nil {
			slog.Warn("Failed to write redirect body",
				slog.String("component", "context"),
				slog.Any("error", err))
		}
	}
}

// hexEscapeNonASCII percent-encodes bytes >= 0x80 so a relative Location value
// stays within HTTP's ASCII header constraint. It mirrors the unexported
// net/http helper http.Redirect applies to the absolute-path branch, and only
// touches non-ASCII bytes — ASCII path delimiters ("/", ".", "?") are preserved,
// unlike url.PathEscape which would mangle them.
func hexEscapeNonASCII(s string) string {
	const upperhex = "0123456789ABCDEF"
	hasNonASCII := false
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			hasNonASCII = true
			break
		}
	}
	if !hasNonASCII {
		return s
	}
	var b []byte
	for i := 0; i < len(s); i++ {
		if c := s[i]; c >= 0x80 {
			b = append(b, '%', upperhex[c>>4], upperhex[c&0x0f])
		} else {
			b = append(b, c)
		}
	}
	return string(b)
}
