package inspect

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	lt "github.com/livetemplate/livetemplate"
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

// cached gives each page a time in the cache of the browser, after core wrote its headers.
type cached struct{ http.ResponseWriter }

func (w cached) WriteHeader(status int) {
	w.Header().Set("Cache-Control", "max-age=60")
	w.ResponseWriter.WriteHeader(status)
}

// TestPrefetchBehindCacheHeader: a middleware or a proxy can let the browser keep each answer. The
// answer to an early load must not show at the click.
func TestPrefetchBehindCacheHeader(t *testing.T) {
	log := &requestLog{}
	page := lt.Must(lt.New("cached", lt.WithParseText(backPage), lt.WithWebSocketDisabled())).Handle(backCtrl{log: log}, lt.AsState(&backState{}))
	mux := http.NewServeMux()
	serveClient(mux, clientBundle(t))
	mux.HandleFunc("GET /{kind}/other", func(w http.ResponseWriter, r *http.Request) {
		log.add("load " + r.Header.Get("Sec-Purpose"))
		page.ServeHTTP(cached{w}, r)
	})
	mux.Handle("/", page)
	base := strings.TrimSuffix(serve(t, mux), "/")
	// The browser keeps no answer of a server with a test certificate, so this one has no TLS. The
	// flag lets the browser send Sec-Purpose there.
	ctx := startChrome(t, "--unsafely-treat-insecure-origin-as-secure="+base)
	for kind, early := range map[string]string{
		"rule": `{const s=document.createElement("script");s.type="speculationrules";s.textContent=JSON.stringify({prefetch:[{urls:["/rule/other"],eagerness:"immediate"}]});document.head.append(s)}`,
		"link": `document.head.insertAdjacentHTML("beforeend",'<link rel="prefetch" href="/link/other">')`,
	} {
		t.Run(kind, func(t *testing.T) {
			a := &linkApp{T: t, ctx: ctx, log: log, base: base}
			a.open("/page")
			a.js(early)
			time.Sleep(700 * time.Millisecond)
			if got := log.take(); !slices.Equal(got, []string{"load prefetch"}) {
				t.Fatalf("the server got %q", got)
			}
			a.js(`document.querySelector("#other").href="/` + kind + `/other";document.querySelector("#other").click()`)
			waitFor(t, ctx, "the page", `location.pathname==="/`+kind+`/other"&&`+linkReady)
		})
	}
}
