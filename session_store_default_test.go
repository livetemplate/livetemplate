package livetemplate

import (
	"io"
	"runtime"
	"testing"
	"time"
)

// TestNewStartsNoGoroutine: an app can make a template for each request, or
// send its updates itself. Only a template that serves pages needs a store.
func TestNewStartsNoGoroutine(t *testing.T) {
	before := runtime.NumGoroutine()
	for i := range 50 {
		page := Must(New("page", WithParseText(`<p>{{.}}</p>`))).NewPage()
		if err := page.Update(io.Discard, i); err != nil {
			t.Fatal(err)
		}
	}
	after := runtime.NumGoroutine()
	for range 100 { // goroutines of an earlier test can still end
		if after < before+25 {
			break
		}
		time.Sleep(10 * time.Millisecond)
		after = runtime.NumGoroutine()
	}
	if after >= before+25 {
		t.Errorf("50 templates started %d goroutines", after-before)
	}

	tmpl := Must(New("page", WithParseText(`<p>{{.}}</p>`)))
	state := struct{}{}
	one, two := tmpl.Handle(&struct{}{}, AsState(&state)).(*liveHandler), tmpl.Handle(&struct{}{}, AsState(&state)).(*liveHandler)
	if one.config.SessionStore == nil || one.config.SessionStore != two.config.SessionStore {
		t.Error("two handlers of one template must share the default store")
	}
}
