package inspect

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	lt "github.com/livetemplate/livetemplate"
)

type redirectState struct{ User string }

type redirectCtrl struct{ auth *lt.CookieAuthenticator }

func (c redirectCtrl) Mount(s redirectState, ctx *lt.Context) (redirectState, error) {
	s.User = ctx.UserID()
	if to := ctx.GetString("leave"); to != "" && ctx.IsInitialMount() { // a sign-out link
		if err := c.auth.SignOut(ctx); err != nil {
			return s, err
		}
		return s, ctx.Redirect(to, http.StatusSeeOther)
	}
	return s, nil
}

func (c redirectCtrl) SignIn(s redirectState, ctx *lt.Context) (redirectState, error) {
	if err := c.auth.SignIn(ctx, "bob"); err != nil {
		return s, err
	}
	return s, ctx.Redirect(ctx.GetString("to"), http.StatusSeeOther)
}

func (c redirectCtrl) SignOut(s redirectState, ctx *lt.Context) (redirectState, error) {
	if err := c.auth.SignOut(ctx); err != nil {
		return s, err
	}
	return s, ctx.Redirect(ctx.GetString("to"), http.StatusSeeOther)
}

func (c redirectCtrl) EndSession(s redirectState, ctx *lt.Context) (redirectState, error) {
	if err := ctx.EndSession(); err != nil {
		return s, err
	}
	return s, ctx.Redirect(ctx.GetString("to"), http.StatusSeeOther)
}

// The page after a sign-in or a sign-out is the page of the redirect, also if the client sends the
// form and if the session of its own page is over.
func TestSessionRedirect(t *testing.T) {
	for _, transport := range []string{"WebSocket", "HTTP"} {
		t.Run(transport, func(t *testing.T) {
			auth := lt.NewCookieAuthenticator("login", func(_ context.Context, token string) (string, error) { return token, nil })
			intercept, ready := " lvt-form:no-intercept", clientReady // a WebSocket cannot set the login cookie
			opts := []lt.Option{lt.WithAuthenticator(auth), lt.WithPermissiveOriginCheck()}
			if transport == "HTTP" {
				intercept, ready = "", `!!window.liveTemplateClient&&liveTemplateClient.isReady()`
				opts = append(opts, lt.WithWebSocketDisabled())
			}
			tmpl, err := lt.New("page", append(opts, lt.WithParseText(`<!DOCTYPE html><html><head><title>P</title></head><body><b>{{.User}}</b>
<form method="post"`+intercept+`><input name="to"><input name="note"><button name="signIn">In</button><button name="signOut">Out</button><button name="endSession">End</button></form>
<a href="/leave?leave=/next">Next</a><a href="/leave?leave=/bye">Bye</a> <a href="/leave?leave=/start">Start</a>
<script src="/client.js"></script></body></html>`))...)
			if err != nil {
				t.Fatal(err)
			}
			mux := http.NewServeMux()
			mux.Handle("/", tmpl.Handle(redirectCtrl{auth}, lt.AsState(&redirectState{})))
			serveClient(mux, clientBundle(t))
			mux.HandleFunc("/bye", func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/html")
				_, _ = w.Write([]byte("<!DOCTYPE html><b>plain</b>"))
			})
			mux.HandleFunc("/as/", func(w http.ResponseWriter, r *http.Request) { // HttpOnly, so no script can do it
				http.SetCookie(w, &http.Cookie{Name: "login", Value: strings.TrimPrefix(r.URL.Path, "/as/"), Path: "/", HttpOnly: true})
			})
			b := &endBrowser{t: t, base: serve(t, mux)}
			b.first, _ = startTab(t, func() string { return "" })
			for _, target := range []string{"/next", "/bye", "/start"} {
				for _, way := range []string{"signIn", "signOut", "endSession", "link"} {
					before, after := "alice", ""
					switch way {
					case "signIn":
						before, after = "", "bob"
					case "endSession":
						after = "alice" // the app did not delete the login
					}
					click := fmt.Sprintf(`void(document.querySelector("[name=to]").value=%q, document.querySelector("[name=%s]").click())`, target, way)
					if way == "link" { // the client can put the page of a link into this page

						click = fmt.Sprintf(`void document.querySelector('[href$=%q]').click()`, target)
					}
					arrived := fmt.Sprintf(`!window.isOld&&location.pathname===%q&&document.querySelector("b")?.textContent===%q&&`, target, after) + ready
					if target == "/bye" {
						arrived = `location.pathname==="/bye"&&document.querySelector("b")?.textContent==="plain"`
					}
					b.run(b.first, chromedp.Navigate(b.base+"/as/"+before), chromedp.Navigate(b.base+"/start"))
					waitFor(t, b.first, "the page before "+way, ready+fmt.Sprintf(`&&document.querySelector("b").textContent===%q`, before))
					b.run(b.first, chromedp.SendKeys("[name=note]", "PRIVATE"), chromedp.Evaluate(fmt.Sprintf("window.isOld=%v", way != "link"), nil), chromedp.Evaluate(click, nil))
					var got string
					for end := time.Now().Add(5 * time.Second); ; time.Sleep(50 * time.Millisecond) {
						ok := false
						if chromedp.Run(b.first, chromedp.Evaluate(arrived, &ok)) == nil && ok {
							if target != "/bye" && eval[string](t, b.first, `document.querySelector("[name=note]").value`) != "" {
								t.Errorf("%s to %s: the text of before is in the page", way, target)
							}
							break
						}
						if time.Now().After(end) {
							_ = chromedp.Run(b.first, chromedp.Evaluate(`location.pathname+" with "+document.querySelector("b")?.textContent`, &got))
							t.Errorf("%s to %s: the browser is at %s", way, target, got)
							break
						}
					}
				}
			}
		})
	}
}
