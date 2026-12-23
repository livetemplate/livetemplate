package inspect

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/chromedp/chromedp"
	lt "github.com/livetemplate/livetemplate"
	"github.com/livetemplate/livetemplate/inspect"
)

// serveApp serves an app with a page of its own, with the client of the test.
func serveApp[T any](t *testing.T, bundle []byte, src string, ctrl any, state *T, opts ...lt.Option) string {
	t.Helper()
	tmpl, err := lt.New("page", append(opts, lt.WithParseFS(fstest.MapFS{"page.tmpl": {Data: []byte(src)}}, "page.tmpl"), lt.WithPermissiveOriginCheck())...)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/client.js", func(w http.ResponseWriter, r *http.Request) {
		if bundle == nil {
			http.Redirect(w, r, lt.ClientScriptURL, http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = w.Write(bundle)
	})
	mux.Handle("/", tmpl.Handle(ctrl, lt.AsState(state)))
	return serve(t, mux)
}

// recordsOf waits until rec has n records.
func recordsOf(t *testing.T, rec *inspect.Recorder, n int) []inspect.Record {
	t.Helper()
	for range 200 {
		if len(rec.Records()) >= n {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	records := rec.Records()
	if len(records) != n {
		t.Fatalf("%d records, want %d", len(records), n)
	}
	return records
}

type privateState struct {
	Class, Hint string
	Hide        bool
}

type privateCtrl struct{}

func (privateCtrl) Mark(s privateState, _ *lt.Context) (privateState, error) {
	s.Class += "x"
	return s, nil
}
func (privateCtrl) Text(s privateState, _ *lt.Context) (privateState, error) {
	s.Hint += "changed"
	return s, nil
}
func (privateCtrl) Hide(s privateState, _ *lt.Context) (privateState, error) {
	s.Hide = !s.Hide
	return s, nil
}

// TestInspectPrivate: a redacted element shows a text that only the browser
// has. The record says if the page is correct, and has no part of the text.
func TestInspectPrivate(t *testing.T) {
	const secret = "4111 private 1111"
	rec := inspect.NewRecorder(inspect.Info{}, nil)
	url := serveApp(t, clientBundle(t), `<!DOCTYPE html><html><head><title>P</title></head><body>
<p>{{.Class}}</p>{{if not .Hide}}<div class="box"><span data-lvt-redact="card" class="c{{.Class}}">{{.Hint}}</span><input name="card" data-lvt-redact class="c{{.Class}}"></div>{{end}}
<button name="mark">Mark</button><button name="text">Text</button><button name="hide">Hide</button><script>localStorage.setItem("lvt-redact:"+document.querySelector("[data-lvt-id]").dataset.lvtId+":card","`+secret+`")</script><script src="/client.js"></script></body></html>`,
		privateCtrl{}, &privateState{Hint: "hidden"}, lt.WithInspect(rec))
	ctx, s := startTab(t, func() string { return "the server runs in the test" })
	if err := chromedp.Run(ctx, chromedp.Navigate(url)); err != nil {
		t.Fatal(err)
	}
	waitFor(t, ctx, "the private text", `document.querySelector("span[data-lvt-redact]")?.textContent===`+quote(secret))
	recordsOf(t, rec, 1)
	for i, button := range []string{"mark", "text", "mark", "hide", "hide", "mark"} {
		if err := chromedp.Run(ctx, chromedp.Click(`button[name=`+button+`]`)); err != nil {
			t.Fatal(err)
		}
		recordsOf(t, rec, i+2)
	}
	if got := eval[string](t, ctx, `document.querySelector("span[data-lvt-redact]").textContent`); got != secret {
		t.Errorf("the page shows %q", got)
	}
	for i, r := range rec.Records() {
		if v := verdict(r); v != inspect.VerdictCorrect && v != inspect.VerdictTooLarge {
			t.Errorf("update %d is %q: %+v", i+1, v, r.Differences)
		}
		b, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		var text strings.Builder
		if err := inspect.WriteText(&text, inspect.Stages(), r, true); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "private") || strings.Contains(text.String(), "private") {
			t.Errorf("the record of update %d has the private text", i+1)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	answers := 0
	for _, f := range s.frames {
		if f.Dir != "to server" {
			continue
		}
		if strings.Contains(string(f.Data), "__inspect__") {
			answers++
		}
		if strings.Contains(string(f.Data), "private") {
			t.Errorf("the browser sent the private text: %s", f.Data)
		}
	}
	if answers != 7 {
		t.Errorf("%d answers, want 7", answers)
	}
}

type countState struct {
	N int `lvt:"persist"`
}

type countCtrl struct{}

func (countCtrl) Up(s countState, _ *lt.Context) (countState, error) {
	s.N++
	return s, nil
}

// TestInspectWithoutWebSocket: the browser answers over HTTP.
func TestInspectWithoutWebSocket(t *testing.T) {
	rec := inspect.NewRecorder(inspect.Info{}, nil)
	url := serveApp(t, clientBundle(t), `<!DOCTYPE html><html><head><title>C</title></head><body><p>{{.N}}</p><button name="up">Up</button><script src="/client.js"></script></body></html>`,
		countCtrl{}, &countState{}, lt.WithWebSocketDisabled(), lt.WithInspect(rec))
	ctx, _ := startTab(t, func() string { return "the server runs in the test" })
	if err := chromedp.Run(ctx, chromedp.Navigate(url), chromedp.WaitVisible("button")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, ctx, "the client", `!!window.liveTemplateClient`)
	first := len(rec.Records()) // the client can ask for the first tree
	for i := range 2 {
		if err := chromedp.Run(ctx, chromedp.Click(`button[name=up]`)); err != nil {
			t.Fatal(err)
		}
		waitFor(t, ctx, "the new page", fmt.Sprintf(`document.querySelector("p").textContent==="%d"`, i+1))
	}
	records := recordsOf(t, rec, first+2)
	for i, r := range records[first:] {
		if v := verdict(r); v != inspect.VerdictCorrect || r.After.Value == nil || !strings.Contains(*r.After.Value, fmt.Sprintf("<p>%d</p>", i+1)) {
			t.Errorf("click %d is %q, with the page %+v", i+1, v, r.After)
		}
	}
}

type price struct {
	ID string
	N  int
}

type pricesState struct{ Rows []price }

type pricesCtrl struct{}

func (pricesCtrl) Up(s pricesState, _ *lt.Context) (pricesState, error) {
	s.Rows = slices.Clone(s.Rows)
	s.Rows[1].N++
	return s, nil
}

// TestInspectNamesTheScriptOfAnApp: a script of the app changes a row that the
// update does not touch, so the change stays. The tool must name the place.
func TestInspectNamesTheScriptOfAnApp(t *testing.T) {
	rec := inspect.NewRecorder(inspect.Info{}, nil)
	url := serveApp(t, clientBundle(t), `<!DOCTYPE html><html><head><title>S</title></head><body><ul>{{range .Rows}}<li data-key="{{.ID}}">{{.N}} EUR</li>{{end}}</ul><button name="up">Up</button>
<script>addEventListener("click",()=>{document.querySelector("li").textContent="9 EUR"},true)</script><script src="/client.js"></script></body></html>`,
		pricesCtrl{}, &pricesState{Rows: []price{{"tea", 1}, {"milk", 2}}}, lt.WithInspect(rec))
	ctx, _ := startTab(t, func() string { return "the server runs in the test" })
	if err := chromedp.Run(ctx, chromedp.Navigate(url)); err != nil {
		t.Fatal(err)
	}
	recordsOf(t, rec, 1)
	if err := chromedp.Run(ctx, chromedp.Click(`button[name=up]`)); err != nil {
		t.Fatal(err)
	}
	r := recordsOf(t, rec, 2)[1]
	if d := r.Differences; verdict(r) != inspect.VerdictWrong || len(d) != 1 || d[0].Path != `ul > li[data-key="tea"]` || d[0].Kind != "text" || d[0].Got != "9 EUR" {
		t.Errorf("the page is %q, with the differences %+v", verdict(r), d)
	}
}

// TestSamePageInChrome writes hard HTML into a page of Chrome, and reads it
// back. The tool must find that the page is correct.
func TestSamePageInChrome(t *testing.T) {
	rec := inspect.NewRecorder(inspect.Info{}, nil)
	_ = lt.WithInspect(rec) // it sets the comparison
	ctx, _ := startTab(t, func() string { return "no server" })
	for i, page := range []string{
		"<pre>\n\nx\n</pre>", "<textarea>\n\n a\n</textarea>", "<p>a\r\nb\rc</p>", `<p class="a" class="b" title='"'>&amp;&lt;&nbsp;&copy;</p>`,
		`<table>text<tr><td>1</td></tr><p>out</p></table>`, `<table><caption>c</caption><thead><tr><th>h</th></tr></thead><tr><td>1<td>2</table>`,
		`<select><option value="1" selected>one<option>two</select>`, `<select><optgroup label="g"><option>a</option></optgroup></select>`,
		`<ul><li>a<li>b<ul><li>c</ul></ul>`, `<p>a<div>b</div>c</p>`, `<b><i>a</b>b</i>`, `<a href="1">a<a href="2">b</a>`,
		`<svg viewBox="0 0 1 1"><linearGradient id="g"/><a xlink:href="#g"><path d="M0 0"/></a><foreignObject><p>x</p></foreignObject></svg>`, `<math><mi>x</mi></math>`,
		`<template><p>a</p></template><noscript><p>b</p></noscript>`, `<!-- c --><p>a<!-- d -->b</p>`, `<input value="a" disabled><br/><img src="data:," alt="">`,
		`<button name="a"><span>x</span></button><details open><summary>s</summary>t</details><dialog open>d</dialog>`, "<script>if (1 < 2 && 3) {}</script><style>a > b {}</style>",
	} {
		id := rec.NextID()
		rec.Start(inspect.Record{ID: id, Correct: inspect.Part[string]{Source: inspect.SourceExample, Value: &page}}, "chrome")
		rec.Sent(id)
		after := eval[string](t, ctx, `(()=>{const d=document.createElement("div");d.innerHTML=`+quote(page)+`;document.body.replaceChildren(d);return d.innerHTML})()`)
		b, err := json.Marshal(map[string]any{"action": "__inspect__", "data": map[string]any{"number": id, "page": "p", "after": after}})
		if err != nil {
			t.Fatal(err)
		}
		rec.Answer("chrome", b)
		if r := recordsOf(t, rec, i+1)[i]; verdict(r) != inspect.VerdictCorrect {
			t.Errorf("%s\nin Chrome is\n%s\n%s: %+v", page, after, verdict(r), r.Differences)
		}
	}
}
