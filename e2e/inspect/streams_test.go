package inspect

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/livetemplate/livetemplate/inspect/exampleapp"
)

// bareHTML is the rendered page without its styles and scripts, which can hold
// the same words as the page.
const bareHTML = `(e=>{e.querySelectorAll("style,script:not([src])").forEach(x=>x.remove());return e.outerHTML})(document.documentElement.cloneNode(true))`

// streams keeps what a browser test sees: each WebSocket frame and each
// console line of the tab. Ping and pong frames are left out.
type streams struct {
	mu      sync.Mutex
	frames  []exampleapp.Frame
	console []string
}

func (s *streams) listen(ctx context.Context) {
	chromedp.ListenTarget(ctx, func(ev interface{}) {
		var f *exampleapp.Frame
		var line string
		switch e := ev.(type) {
		case *network.EventWebSocketFrameReceived:
			f = &exampleapp.Frame{Dir: "to browser", Size: len(e.Response.PayloadData), Data: json.RawMessage(e.Response.PayloadData)}
		case *network.EventWebSocketFrameSent:
			f = &exampleapp.Frame{Dir: "to server", Size: len(e.Response.PayloadData), Data: json.RawMessage(e.Response.PayloadData)}
		case *runtime.EventConsoleAPICalled:
			parts := make([]string, 0, len(e.Args))
			for _, a := range e.Args {
				parts = append(parts, string(a.Value))
			}
			line = string(e.Type) + ": " + strings.Join(parts, " ")
		case *runtime.EventExceptionThrown:
			line = "exception: " + e.ExceptionDetails.Error()
		default:
			return
		}
		if f != nil && (strings.Contains(string(f.Data), "__ping__") || strings.Contains(string(f.Data), `"pong"`)) {
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if f != nil {
			s.frames = append(s.frames, *f)
		} else {
			s.console = append(s.console, line)
		}
	})
}

func (s *streams) mark() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.frames)
}

// since gives the frames after mark, but not the answers of the client to core.
// They hold the page, and belong to the record.
func (s *streams) since(mark int) []exampleapp.Frame {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(s.frames[mark:]), func(f exampleapp.Frame) bool {
		return bytes.HasPrefix(f.Data, []byte(`{"action":"__inspect__"`))
	})
}

// waitToBrowser waits until a frame to the browser comes after mark.
func (s *streams) waitToBrowser(t *testing.T, mark int) {
	t.Helper()
	const timeout = 10 * time.Second
	deadline := time.Now().Add(timeout)
	for {
		for _, f := range s.since(mark) {
			if f.Dir == "to browser" {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("no frame to the browser in %s", timeout)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// dumpOnFailure prints the console, the server log, each WebSocket frame and
// the page's HTML, without its styles and scripts, when the test fails. In a
// subtest it prints only what came after this call.
func (s *streams) dumpOnFailure(t *testing.T, ctx context.Context, serverLog func() string) {
	s.mu.Lock()
	frames, console := len(s.frames), len(s.console)
	s.mu.Unlock()
	t.Cleanup(func() {
		if !t.Failed() {
			return
		}
		var html string
		dctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		_ = chromedp.Run(dctx, chromedp.Evaluate(bareHTML, &html))
		s.mu.Lock()
		defer s.mu.Unlock()
		t.Logf("console:\n%s", strings.Join(s.console[console:], "\n"))
		t.Logf("server log:\n%s", serverLog())
		for _, f := range s.frames[frames:] {
			t.Logf("ws %s %d %s", f.Dir, f.Size, f.Data)
		}
		t.Logf("html:\n%s", html)
	})
}
