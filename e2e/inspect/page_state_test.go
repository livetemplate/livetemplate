package inspect

import (
	"net/http"
	"strconv"
	"testing"

	"github.com/chromedp/chromedp"
	lt "github.com/livetemplate/livetemplate"
)

type feedState struct {
	Rows []int
	Box  bool
}

type feedCtrl struct{}

func (feedCtrl) LoadMore(s feedState, _ *lt.Context) (feedState, error) {
	for range 40 {
		s.Rows = append(s.Rows, len(s.Rows))
	}
	return s, nil
}

func (feedCtrl) Switch(s feedState, _ *lt.Context) (feedState, error) {
	s.Box = !s.Box
	return s, nil
}

// TestHiddenTabConnectsAgain: the page stays when a tab was hidden and its client
// connects again. So an update still keeps the focus and the selection of a field,
// and the end of a list still loads more.
func TestHiddenTabConnectsAgain(t *testing.T) {
	bundle := clientBundle(t)
	ctx, _ := startTab(t, func() string { return "the server runs in the test" })
	run := func(actions ...chromedp.Action) {
		t.Helper()
		if err := chromedp.Run(ctx, actions...); err != nil {
			t.Fatal(err)
		}
	}
	const field = `<input id="note" name="note" value="some text">`
	page := `<!DOCTYPE html><html><head><title>Feed</title></head><body>` +
		`{{if .Box}}<section>` + field + `</section>{{else}}<div>` + field + `</div>{{end}}` +
		`<ul>{{range .Rows}}<li data-key="{{.}}" style="height:50px">{{.}}</li>{{end}}</ul><div lvt-scroll-sentinel>end</div>` +
		`<script src="/client.js"></script></body></html>`
	rows := make([]int, 40)
	for i := range rows {
		rows[i] = i
	}
	run(chromedp.Navigate(serveApp(t, bundle, page, feedCtrl{}, &feedState{Rows: rows})), chromedp.WaitReady("body"))
	waitFor(t, ctx, "the client", `!!window.liveTemplateClient&&liveTemplateClient.isReady()`)

	run(chromedp.Focus("#note"), chromedp.Evaluate(`document.querySelector("#note").setSelectionRange(2,6);
		document.querySelector("[data-lvt-id]").addEventListener("lvt:reconnected",()=>window.back=true);
		window.dispatchEvent(new PageTransitionEvent("pageshow",{persisted:true}))`, nil))
	waitFor(t, ctx, "the new connection", `!!window.back`)
	waitFor(t, ctx, "the first tree", `liveTemplateClient.messageCount>1`)

	run(chromedp.Evaluate(`liveTemplateClient.send({action:"switch"})`, nil))
	waitFor(t, ctx, "the box", `!!document.querySelector("section")`)
	const state = `(e=>[document.activeElement===e,e.selectionStart,e.selectionEnd].join())(document.querySelector("section #note"))`
	if got := eval[string](t, ctx, state); got != "true,2,6" {
		t.Errorf("the focus and the selection of the field are %q, want true,2,6", got)
	}

	if n := eval[int](t, ctx, `document.querySelectorAll("li").length`); n != 40 {
		t.Fatalf("%d rows before the scroll, want 40", n)
	}
	run(chromedp.Evaluate(`window.scrollTo(0,document.body.scrollHeight)`, nil))
	waitFor(t, ctx, "more rows", `document.querySelectorAll("li").length>=80`)
}

// TestLinkChangesPageTags: after a link to another page of the app, <html> and
// <body> have the attributes of that page. What a script set stays.
func TestLinkChangesPageTags(t *testing.T) {
	bundle := clientBundle(t)
	ctx, _ := startTab(t, func() string { return "the server runs in the test" })
	mux := http.NewServeMux()
	serveClient(mux, bundle)
	for path, tags := range map[string][2]string{
		"/one": {`<html lang="en" class="home">`, `<body class="wide" data-page="one">`},
		"/two": {`<html lang="de" class="about">`, `<body class="narrow">`},
	} {
		page := `<!DOCTYPE html>` + tags[0] + `<head><title>` + path + `</title></head>` + tags[1] +
			`<h1>` + path + `</h1><a href="/one">one</a> <a href="/two">two</a><script src="/client.js"></script></body></html>`
		tmpl := lt.Must(lt.New("page", lt.WithParseText(page)))
		mux.Handle(path, tmpl.Handle(countCtrl{}, lt.AsState(&countState{})))
	}
	url := serve(t, mux)
	const tags = `[document.documentElement,document.body].map(e=>[...e.attributes].map(a=>a.name+"="+a.value).sort().join(" ")).join(" | ")`
	follow := func(to string) {
		t.Helper()
		if err := chromedp.Run(ctx, chromedp.Click(`a[href="`+to+`"]`)); err != nil {
			t.Fatal(err)
		}
		waitFor(t, ctx, to, `document.querySelector("h1").textContent==="`+to+`"&&window.same===true&&liveTemplateClient.isReady()`)
	}
	if err := chromedp.Run(ctx, chromedp.Navigate(url+"/one"), chromedp.WaitReady("body")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, ctx, "the client", `!!window.liveTemplateClient&&liveTemplateClient.isReady()`)
	if err := chromedp.Run(ctx, chromedp.Evaluate(`window.same=true;document.documentElement.dataset.theme="dark";document.body.classList.add("menu-open")`, nil)); err != nil {
		t.Fatal(err)
	}
	follow("/two")
	if got, want := eval[string](t, ctx, tags), `class=about data-theme=dark lang=de | class=menu-open narrow`; got != want {
		t.Errorf("on page two the tags have %q, want %q", got, want)
	}
	follow("/one")
	if got, want := eval[string](t, ctx, tags), `class=home data-theme=dark lang=en | class=menu-open wide data-page=one`; got != want {
		t.Errorf("back on page one the tags have %q, want %q", got, want)
	}
}

type lookState struct {
	Lang          string `lvt:"persist"`
	Dark, Compact bool   `lvt:"persist"`
}

type lookCtrl struct{}

func (lookCtrl) Change(s lookState, _ *lt.Context) (lookState, error) {
	return lookState{Lang: "de", Dark: !s.Dark}, nil
}

// TestUpdateChangesPageTags: an action changes the attributes of <html> and <body>.
// What a script set stays, also before the client started, and a style that reads an attribute follows it.
func TestUpdateChangesPageTags(t *testing.T) {
	const page = `<!DOCTYPE html><html lang="{{.Lang}}" class="light"><head><title>L</title><script>document.documentElement.className="light js"</script><style>body{color:rgb(1,1,1)}[data-theme=dark]{color:rgb(9,9,9)}</style></head>` +
		`<body data-theme="{{if .Dark}}dark{{else}}light{{end}}" class="wide{{if .Compact}} compact{{end}}" {{if .Compact}}data-rows="3"{{end}} @click="x > 1">` +
		`<button name="change">Change</button><script src="/client.js"></script></body></html>`
	for name, opts := range map[string][]lt.Option{"WebSocket": nil, "HTTP": {lt.WithWebSocketDisabled()}} {
		t.Run(name, func(t *testing.T) {
			ctx, _ := startTab(t, func() string { return "the server runs in the test" })
			url := serveApp(t, clientBundle(t), page, lookCtrl{}, &lookState{Lang: "en", Compact: true}, opts...)
			if err := chromedp.Run(ctx, chromedp.Navigate(url), chromedp.WaitReady("body")); err != nil {
				t.Fatal(err)
			}
			waitFor(t, ctx, "the client", `!!window.liveTemplateClient&&liveTemplateClient.isReady()`)
			look := func(want string) {
				t.Helper()
				if err := chromedp.Run(ctx, chromedp.Click(`button`)); err != nil {
					t.Fatal(err)
				}
				waitFor(t, ctx, want, `(b=>[document.documentElement.lang,document.documentElement.className,[...b.attributes].map(a=>a.name+"="+a.value).sort().join(" "),getComputedStyle(b).color].join(" | "))(document.body)===`+strconv.Quote(want))
			}
			if err := chromedp.Run(ctx, chromedp.Evaluate(`document.body.classList.add("menu-open")`, nil)); err != nil {
				t.Fatal(err)
			}
			look("de | light js | @click=x > 1 class=wide menu-open data-theme=dark | rgb(9, 9, 9)")
			look("de | light js | @click=x > 1 class=wide menu-open data-theme=light | rgb(1, 1, 1)")
		})
	}
}
