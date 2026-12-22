package inspect

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/gorilla/websocket"
	lt "github.com/livetemplate/livetemplate"
)

// wireDir has the saved updates of core. wire_fixtures_test.go in the root
// package writes them.
const wireDir = "../../testdata/wire"

type savedUpdates struct {
	Name  string
	Steps []struct {
		Message, HTML, Title string
		InPlace              bool
	}
}

// replay is a server for one saved case: the first page, the client, and a
// WebSocket that sends a message for each value in next.
func replay(t *testing.T, c savedUpdates, bundle []byte) (url string, next chan<- struct{}) {
	t.Helper()
	ln, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	send := make(chan struct{})
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	mux := http.NewServeMux()
	mux.HandleFunc("/client.js", func(w http.ResponseWriter, r *http.Request) {
		if bundle == nil {
			http.Redirect(w, r, lt.ClientScriptURL, http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = w.Write(bundle)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if !websocket.IsWebSocketUpgrade(r) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("X-LiveTemplate-WebSocket", "enabled")
			_, _ = fmt.Fprintf(w, `<!DOCTYPE html><html><head><title></title><script>window.__lvtTargetedHits=0;window.__updates=0;document.addEventListener("lvt:updated",()=>window.__updates++,true)</script></head><body><div data-lvt-id="w">%s</div><script src="/client.js"></script></body></html>`, c.Steps[0].HTML)
			return
		}
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = ws.Close() }()
		closed := make(chan struct{})
		go func() {
			defer close(closed)
			for {
				if _, _, err := ws.ReadMessage(); err != nil {
					return
				}
			}
		}()
		for _, s := range c.Steps {
			select {
			case <-send:
			case <-closed:
				return
			}
			if ws.WriteMessage(websocket.TextMessage, []byte(s.Message)) != nil {
				return
			}
		}
		<-closed
	})
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return fmt.Sprintf("http://host.docker.internal:%d/", ln.Addr().(*net.TCPAddr).Port), send
}

// TestWireFixturesInChrome applies each saved update of core in real Chrome,
// and compares the page with html/template's page. The client comes from
// LVT_CLIENT_BUNDLE, or else it is the pinned one.
func TestWireFixturesInChrome(t *testing.T) {
	var bundle []byte
	if p := os.Getenv("LVT_CLIENT_BUNDLE"); p != "" {
		var err error
		if bundle, err = os.ReadFile(p); err != nil {
			t.Fatal(err)
		}
	}
	files, err := filepath.Glob(filepath.Join(wireDir, "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no saved updates in %s: %v", wireDir, err)
	}
	ctx, s := startTab(t, func() string { return "the server runs in the test, and only replays the messages" })
	for _, file := range files {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var c savedUpdates
		if err := json.Unmarshal(b, &c); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		t.Run(c.Name, func(t *testing.T) {
			url, next := replay(t, c, bundle)
			if err := chromedp.Run(ctx, chromedp.Navigate(url)); err != nil {
				t.Fatal(err)
			}
			for i, step := range c.Steps {
				if i == 1 { // the client is there after the first message
					eval[bool](t, ctx, `(()=>{const r=window.liveTemplateClient.treeRenderer,f=r.renderState;window.__whole=0;r.renderState=function(){window.__whole++;return f.apply(this,arguments)};return true})()`)
				}
				eval[int](t, ctx, `window.__whole=window.__lvtTargetedHits=0`)
				select {
				case next <- struct{}{}:
				case <-time.After(10 * time.Second):
					t.Fatalf("step %d: the client did not connect", i+1)
				}
				waitFor(t, ctx, fmt.Sprintf("update %d", i+1), fmt.Sprintf(`window.__updates===%d`, i+1))
				got := eval[[]string](t, ctx, fmt.Sprintf(`(()=>{const p=h=>{const d=document.createElement("div");d.innerHTML=h;return d};const w=document.querySelector("[data-lvt-id]");return [w.innerHTML,p(%s).innerHTML,document.title,p(%s).textContent]})()`, quote(step.HTML), quote(step.Title)))
				if got[0] != got[1] {
					t.Errorf("step %d: the page is\n  %s\nhtml/template gives\n  %s", i+1, got[0], got[1])
				}
				if step.Title != "" && got[2] != got[3] {
					t.Errorf("step %d: the title is %q, want %q", i+1, got[2], got[3])
				}
				if step.InPlace {
					if n := eval[[]int](t, ctx, `[window.__lvtTargetedHits,window.__whole]`); n[0] == 0 || n[1] != 0 {
						t.Errorf("step %d: the client compared the whole page: %d lists changed in place, %d full renders", i+1, n[0], n[1])
					}
				}
			}
		})
	}
	checkConsole(t, s)
	t.Logf("%d saved cases: %s", len(files), strings.ReplaceAll(strings.Join(files, " "), wireDir+"/", ""))
}
