package livetemplate

import (
	"net/http"
	"strings"
)

// A browser can fetch the page of a link before the click. Perhaps nobody opens this page, so the
// fetch is no visit and leaves nothing behind. If the page would leave something, core answers
// with refuseEarly, and the browser loads the page at the click.

func isEarlyFetch(r *http.Request) bool {
	return strings.HasPrefix(r.Header.Get("Sec-Purpose"), "prefetch")
}

// leavesWithoutMount says what core knows before Mount: the page would use up a flash, or it
// would become the last page of the session. The page that the user sees would then lose its
// stored fields, see openedRecord.
func (h *liveHandler) leavesWithoutMount(r *http.Request) bool {
	flash, err := r.Cookie(flashCookieName)
	return h.persistable != nil || err == nil && flash.Value != ""
}

func refuseEarly(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusServiceUnavailable)
}

// earlyWriter refuses an answer that sets or deletes a cookie. It is a flash, a sign-in or a new
// session, and the browser would have it from a page that nobody opened.
type earlyWriter struct {
	http.ResponseWriter
	cookies          int // that middleware set before core
	wrote, isRefused bool
}

func (w *earlyWriter) WriteHeader(status int) {
	header := w.Header()
	if !w.wrote && len(header["Set-Cookie"]) > w.cookies {
		w.wrote, w.isRefused = true, true
		header["Set-Cookie"] = header["Set-Cookie"][:w.cookies]
		for _, name := range []string{"Location", "Content-Type", "Content-Length", "Clear-Site-Data"} {
			header.Del(name)
		}
		refuseEarly(w.ResponseWriter)
	}
	if !w.isRefused {
		w.wrote = w.wrote || status >= http.StatusOK
		w.ResponseWriter.WriteHeader(status)
	}
}

func (w *earlyWriter) Write(b []byte) (int, error) {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	if w.isRefused {
		return len(b), nil
	}
	return w.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach the writer underneath.
func (w *earlyWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
