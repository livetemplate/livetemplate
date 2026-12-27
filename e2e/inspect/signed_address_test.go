package inspect

import (
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/chromedp/chromedp"
	lt "github.com/livetemplate/livetemplate"
)

// TestSignedAddressInChrome: middleware checks a signature over the whole query, so it refuses
// each address with a parameter that it did not sign. The client adds lvt-page, and then tries
// the plain address. Without the check, a page load makes the same requests as before.
func TestSignedAddressInChrome(t *testing.T) {
	bundle := clientBundle(t)
	if bundle == nil {
		t.Skip("needs the client of this change in LVT_CLIENT_BUNDLE")
	}
	const signed = "sig=ok&doc=7"
	for _, test := range []struct {
		name     string
		checks   bool
		options  []lt.Option
		sockets  int // that the page asks for
		requests string
	}{
		{"checked", true, nil, 2, "GET, HEAD"},
		{"not checked", false, nil, 1, "GET, HEAD"},
		{"checked, without a WebSocket", true, []lt.Option{lt.WithWebSocketDisabled()}, 0, "GET, HEAD, GET 403, GET"},
	} {
		t.Run(test.name, func(t *testing.T) {
			tmpl, err := lt.New("page", append([]lt.Option{lt.WithParseText(fileFormPage), lt.WithPermissiveOriginCheck(),
				lt.WithUpload("doc", lt.UploadConfig{MaxFileSize: 1000})}, test.options...)...)
			if err != nil {
				t.Fatal(err)
			}
			app := tmpl.Handle(&fileFormCtrl{}, lt.AsState(&fileFormState{}))
			var mu sync.Mutex
			var requests []string
			sockets := 0
			mux := http.NewServeMux()
			serveClient(mux, bundle)
			mux.HandleFunc("/favicon.ico", http.NotFound)
			mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
				refused := test.checks && r.URL.RawQuery != signed
				mu.Lock()
				if r.Header.Get("Upgrade") != "" {
					sockets++
				} else if r.Method != http.MethodPost {
					request := r.Method
					if refused {
						request += " 403"
					}
					requests = append(requests, request)
				}
				mu.Unlock()
				if refused {
					http.Error(w, "wrong signature", http.StatusForbidden)
					return
				}
				app.ServeHTTP(w, r)
			})
			address := serve(t, mux) + "?" + signed
			ctx, _ := startTab(t, func() string { mu.Lock(); defer mu.Unlock(); return strings.Join(requests, ", ") })
			ready := clientReady
			if test.sockets == 0 {
				ready = `!!window.liveTemplateClient&&liveTemplateClient.isReady()`
			}
			if err := chromedp.Run(ctx, chromedp.Navigate(address)); err != nil {
				t.Fatal(err)
			}
			waitFor(t, ctx, "the client", ready)
			if test.sockets > 0 {
				if err := chromedp.Run(ctx, chromedp.Click("[name=inc]")); err != nil {
					t.Fatal(err)
				}
				waitFor(t, ctx, "a click", `document.querySelector("#count").textContent==="1"`)
			}
			if err := chromedp.Run(ctx, chromedp.Evaluate(`(()=>{
				const files = new DataTransfer(); files.items.add(new File(["x"], "a.txt"));
				document.querySelector("[name=doc]").files = files.files;
				document.querySelector("[name=note]").value = "bad";
				document.querySelector("[name=save]").click();
			})()`, nil)); err != nil {
				t.Fatal(err)
			}
			waitFor(t, ctx, "the error of the form", `document.querySelector("#error").textContent==="not allowed"&&!document.querySelector("fieldset").disabled`)
			mu.Lock()
			defer mu.Unlock()
			if got := strings.Join(requests, ", "); got != test.requests || sockets != test.sockets {
				t.Errorf("the page made %d WebSockets and the requests %s, want %d and %s", sockets, got, test.sockets, test.requests)
			}
		})
	}
}
