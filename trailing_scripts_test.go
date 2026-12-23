package livetemplate

import (
	"io"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestTrailingScripts_NotInLiveUpdates: a full page's trailing <script> tags
// sit after the page wrapper, once, and the WebSocket's first tree leaves
// them out, so the client does not add a second copy inside the wrapper
// (#595).
func TestTrailingScripts_NotInLiveUpdates(t *testing.T) {
	tmpl, err := New("page", WithParseText(`<!DOCTYPE html><html><head><title>t</title></head><body>
<p>{{.Seen}}</p>
<script src="/client.js" defer></script>
</body></html>`))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(tmpl.Handle(&requestController{}, AsState(&requestState{Seen: "hi"})))
	defer srv.Close()

	res, err := srv.Client().Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	page, err := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	html := string(page)
	if n := strings.Count(html, `src="/client.js"`); n != 1 {
		t.Fatalf("the page has the script %d times, want 1:\n%s", n, html)
	}
	// The page has no other div, so the first </div> closes the wrapper.
	if strings.Index(html, `src="/client.js"`) < strings.Index(html, "</div>") {
		t.Errorf("the script is inside the wrapper:\n%s", html)
	}

	ws, msg := connectWSRaw(t, wsDialURL(srv, ""))
	defer func() { _ = ws.Close() }()
	if strings.Contains(string(msg), "client.js") {
		t.Errorf("the first live update carries the trailing script:\n%s", msg)
	}
	if !strings.Contains(string(msg), "hi") {
		t.Errorf("the first live update lacks the page content:\n%s", msg)
	}
}
