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
		tmpl := Must(Must(New("page")).Parse(`<p>{{.}}</p>`))
		if err := tmpl.ExecuteUpdates(io.Discard, i); err != nil {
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

	tmpl := Must(Must(New("page")).Parse(`<p>{{.}}</p>`))
	state := struct{}{}
	one, two := tmpl.Handle(&struct{}{}, AsState(&state)).(*liveHandler), tmpl.Handle(&struct{}{}, AsState(&state)).(*liveHandler)
	if one.config.SessionStore == nil || one.config.SessionStore != two.config.SessionStore {
		t.Error("two handlers of one template must share the default store")
	}

	// An app can clone its template for each request and call Handle on the clone.
	master := Must(Must(New("page")).Parse(`<p>{{.}}</p>`))
	var stores []SessionStore
	for range 2 {
		clone, err := master.Clone()
		if err != nil {
			t.Fatal(err)
		}
		stores = append(stores, clone.Handle(&struct{}{}, AsState(&state)).(*liveHandler).config.SessionStore)
	}
	if stores[0] != stores[1] {
		t.Error("two clones of one template must share the default store")
	}
}
