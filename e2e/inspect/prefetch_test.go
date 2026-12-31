package inspect

import (
	"slices"
	"testing"
	"time"
)

// loadsEarly adds a rule of the app, so the browser loads a page that nobody opened.
func (a *linkApp) loadsEarly(kind, path string) {
	a.Helper()
	a.js(`{const s=document.createElement("script");s.type="speculationrules";s.textContent=JSON.stringify({` + kind + `:[{urls:["` + path + `"],eagerness:"immediate"}]});document.head.append(s)}`)
	time.Sleep(700 * time.Millisecond)
}

// TestPrefetchOfApp: an app can tell the browser to load pages early, with a rule of its own. Such a
// load runs no Mount. The page loads at the click, so it has the newest data and shows its flash.
func TestPrefetchOfApp(t *testing.T) {
	for kind, purpose := range map[string]string{"prefetch": "prefetch", "prerender": "prefetch;prerender"} {
		t.Run(kind, func(t *testing.T) {
			eachBack(t, backCtrl{}, func(t *testing.T, a *linkApp, _ func(string)) {
				a.open("/page")
				a.loadsEarly(kind, "/other")
				if got := a.log.take(); !slices.Contains(got, "load GET /other "+purpose) || len(got) != 1 {
					t.Fatalf("the server got %q", got)
				}
				a.signIn("bob")
				a.js(`document.cookie="lvt-flash=done=Saved;path=/"`)
				a.js(`document.querySelector("#other").click()`)
				a.shows("Saved")
				a.wantPage("/other", "[] bob")
				if got := a.log.take(); !slices.Contains(got, "load GET /other") {
					t.Errorf("the server got %q", got)
				}
			})
		})
		// A flash of a page that nobody opened does not show on the next one.
		t.Run(kind+" of a page with a redirect", func(t *testing.T) {
			eachBack(t, backCtrl{}, func(t *testing.T, a *linkApp, _ func(string)) {
				a.open("/page")
				a.loadsEarly(kind, "/private")
				if got := a.log.take(); !slices.Contains(got, "load GET /private "+purpose) {
					t.Fatalf("the server got %q", got)
				}
				a.js(`document.querySelector("#other").click()`)
				a.wantPage("/other", "[] ann")
				if got := a.text("h1"); got != "" {
					t.Errorf("the next page shows %q", got)
				}
				a.open("/page")
				a.js(`document.querySelector("#private").click()`)
				a.shows("Please sign in")
			})
		})
	}
}
