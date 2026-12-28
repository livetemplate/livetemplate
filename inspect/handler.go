package inspect

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
)

//go:embed page.htm
var page []byte

// policy lets the page run only its own script, and load only its own API.
// The frame that shows the HTML of the app has the same policy, so that HTML
// loads nothing.
var policy = func() string {
	_, script, _ := bytes.Cut(page, []byte(`<script type="module">`))
	script, _, _ = bytes.Cut(script, []byte("</script>"))
	hash := sha256.Sum256(script)
	return "default-src 'none'; script-src 'sha256-" + base64.StdEncoding.EncodeToString(hash[:]) + "'; style-src 'unsafe-inline'; font-src data:; img-src data:; connect-src 'self'; frame-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'"
}()

// ServeHTTP serves the page at / and at /saved/{name}, and the API:
//
//	GET  /updates               the ids and titles of the records
//	GET  /updates/{id}          one record
//	GET  /saved/{name}          a saved set, or the page when a person opens it
//	GET  /templates/{name}      the files of a template, and the rules of Compile
//	GET  /contract              the lines, the catalogue and the commits
func (rec *Recorder) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !rec.allowed(r.Host) {
		http.Error(w, "this host name is not in Info.Hosts of the recorder", http.StatusForbidden)
		return
	}
	w.Header().Set("Content-Security-Policy", policy)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	rec.mux.ServeHTTP(w, r)
}

// allowed stops DNS rebinding: a website that points its own name at this
// address could read the records through the browser of a developer. That
// needs a name, so an IP address is safe.
func (rec *Recorder) allowed(hostport string) bool {
	host, _, err := net.SplitHostPort(hostport)
	if err != nil {
		host = strings.Trim(hostport, "[]")
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if _, err := netip.ParseAddr(host); err == nil || host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	return host != "" && slices.ContainsFunc(rec.info.Hosts, func(h string) bool { return strings.EqualFold(h, host) })
}

func (rec *Recorder) routes() {
	rec.mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) { writePage(w) })
	rec.mux.HandleFunc("GET /contract", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, rec.contract()) })
	rec.mux.HandleFunc("GET /updates", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, rec.updates()) })
	rec.mux.HandleFunc("GET /updates/{id}", rec.getUpdate)
	rec.mux.HandleFunc("GET /templates/{name...}", rec.getTemplate)
	rec.mux.HandleFunc("GET /saved/{name}", rec.getSaved)
	rec.mux.HandleFunc("GET /app", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, rec.appNow()) })
}

func (rec *Recorder) getUpdate(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseUint(r.PathValue("id"), 10, 64)
	u, ok := rec.get(id)
	if err != nil || !ok {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, u)
}

func (rec *Recorder) getTemplate(w http.ResponseWriter, r *http.Request) {
	rec.mu.RLock()
	t, ok := rec.template[r.PathValue("name")]
	rec.mu.RUnlock()
	if !ok {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, t)
}

func (rec *Recorder) getSaved(w http.ResponseWriter, r *http.Request) {
	rec.mu.RLock()
	s, ok := rec.saved[r.PathValue("name")]
	rec.mu.RUnlock()
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Vary", "Accept")
	if strings.Contains(r.Header.Get("Accept"), "text/html") {
		writePage(w)
		return
	}
	writeJSON(w, s)
}

func writePage(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(page)
}

func writeJSON(w http.ResponseWriter, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(b)
}
