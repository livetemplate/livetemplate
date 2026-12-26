package inspect

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/chromedp/chromedp"
	lt "github.com/livetemplate/livetemplate"
	"github.com/livetemplate/livetemplate/inspect"
)

type repairState struct {
	Clicks int // no lvt:"persist": only the connection has it
	News   string
	Rows   []string
}

type repairCtrl struct{ news chan string }

func (repairCtrl) Mount(s repairState, _ *lt.Context) (repairState, error) {
	if s.Rows == nil {
		s.Rows = []string{"a", "b"}
	}
	return s, nil
}

func (c repairCtrl) Feed(s repairState, ctx *lt.Context) (repairState, error) {
	lt.Stream(ctx, "news", func(context.Context) (<-chan string, error) { return c.news, nil },
		func(s repairState, news string) (repairState, error) {
			s.News = news
			return s, nil
		})
	s.News = "feed"
	return s, nil
}

func (repairCtrl) Save(s repairState, ctx *lt.Context) (repairState, error) {
	s.Clicks++
	if ctx.GetString("note") == "bad" {
		return s, lt.FieldError{Field: "note", Message: "not good"}
	}
	return s, nil
}

func (repairCtrl) Row(s repairState, ctx *lt.Context) (repairState, error) {
	i := ctx.GetInt("i")
	s.Rows = append([]string(nil), s.Rows...)
	s.Rows[i] += "!"
	return s, nil
}

func (repairCtrl) Send(s repairState, ctx *lt.Context) (repairState, error) {
	s.News = "file" + ctx.GetString("n")
	return s, nil
}

// If fails is "once", each text that Patch writes gives an error until the client asks
// for the full page, because Patch tries more than one way. asked counts these
// requests. If hold is true, the request waits in held.
const repairPage = `<!DOCTYPE html><html><head><title>R</title></head><body>
<p>{{.Clicks}}</p><i>{{.News}}</i><b>.{{.lvt.Error "note"}}</b>
<ul>{{range $i,$r := .Rows}}<li data-key="{{$i}}">{{$r}}</li>{{end}}</ul>
<form id="save" method="post"><input name="note"><button name="save">Save</button></form>
<form id="file" method="post" enctype="multipart/form-data"><input type="file" name="doc"><input type="hidden" name="n"><button name="send">Send</button></form>
<textarea></textarea>
<script>window.events=[];window.fails="";window.asked=0;const ask=()=>{asked++;if(fails==="once")fails=""};
for(const t of ["done","success","error"])document.addEventListener("lvt:"+t,e=>events.push(t+" "+(e.detail.code||e.detail.success)),true);
{const p=Node.prototype,d=Object.getOwnPropertyDescriptor(p,"nodeValue");Object.defineProperty(p,"nodeValue",{get:d.get,set(v){if(fails)throw new Error("planted");d.set.call(this,v)}});
const w=WebSocket.prototype,send=w.send;w.send=function(m){if(!m.includes("__full__"))return send.call(this,m);ask();if(window.hold)window.held=()=>send.call(this,m);else send.call(this,m)};
const get=window.fetch;window.fetch=function(u,o){if((o?.method??"GET")==="GET")ask();return get.apply(this,arguments)}}</script>
<script src="/client.js"></script></body></html>`

// TestRepairInChrome: Patch fails, and the client brings the right page without an
// act of the user. The form that waits gets its own answer one time.
func TestRepairInChrome(t *testing.T) {
	bundle := clientBundle(t)
	ctx, stream := startTab(t, func() string { return "the server runs in the test" })
	run := func(t *testing.T, actions ...chromedp.Action) {
		t.Helper()
		if err := chromedp.Run(ctx, actions...); err != nil {
			t.Fatal(err)
		}
	}
	js := func(t *testing.T, code string) { t.Helper(); run(t, chromedp.Evaluate(code, nil)) }
	open := func(t *testing.T, c repairCtrl, opts ...lt.Option) {
		t.Helper()
		run(t, chromedp.Navigate(serveApp(t, bundle, repairPage, c, &repairState{}, opts...)), chromedp.WaitVisible("button[name=save]"))
		waitFor(t, ctx, "the client", `!!window.liveTemplateClient&&liveTemplateClient.isReady()`)
	}
	save := func(t *testing.T, note string) {
		t.Helper()
		js(t, `document.querySelector("#save input").value=""`)
		run(t, chromedp.SendKeys("#save input", note), chromedp.Click("button[name=save]"))
	}
	const idle = `!document.querySelector("#save").hasAttribute("aria-busy")`
	page := func(t *testing.T, want string) {
		t.Helper()
		const got = `["p","i","b","ul"].map(s=>document.querySelector(s).textContent).join("|")`
		waitFor(t, ctx, want, got+`===`+quoted(want))
	}
	once := func(t *testing.T) {
		t.Helper()
		if got := eval[string](t, ctx, `asked+fails`); got != "1" {
			t.Errorf("the requests for the full page: %s, want 1", got)
		}
	}
	events := func(t *testing.T, want string) {
		t.Helper()
		if got := eval[string](t, ctx, appEvents); got != want {
			t.Errorf("the app got the events %q, want %q", got, want)
		}
	}

	t.Run("WebSocket", func(t *testing.T) {
		rec := inspect.NewRecorder(inspect.Info{}, nil)
		c := repairCtrl{news: make(chan string, 1)}
		open(t, c, lt.WithInspect(rec))
		js(t, `liveTemplateClient.send({action:"feed"})`)
		page(t, "0|feed|.|ab")
		save(t, "good")
		page(t, "1|feed|.|ab")
		waitFor(t, ctx, "the open form", idle)
		js(t, `events.length=0`)

		run(t, chromedp.SendKeys("textarea", "my text"))
		js(t, `fails="once";hold=true`)
		save(t, "bad")
		waitFor(t, ctx, "the request for the full page", `!!window.held`)
		mark := stream.mark()
		c.news <- "push"
		stream.waitToBrowser(t, mark)
		if busy := eval[bool](t, ctx, "!"+idle); !busy {
			t.Error("the form opened before the page was right")
		}
		events(t, "")
		js(t, `held()`)
		page(t, "1|push|.not good|ab")
		waitFor(t, ctx, "the open form", idle)
		events(t, "done false, error false")
		if text := eval[string](t, ctx, `document.querySelector("textarea").value`); text != "my text" {
			t.Errorf("the other field has %q", text)
		}
		records := recordsOf(t, rec, 6)
		failed, repaired := records[3], records[5]
		if f := failed.Fault.Value; verdict(failed) != inspect.VerdictWrong || f == nil || f.Stage != "patch" || f.Because != "Error: planted" {
			t.Errorf("the record of the failed update is %q, with the fault %+v, and says %s", verdict(failed), failed.Fault, failed.Note)
		}
		if v := verdict(repaired); v != inspect.VerdictCorrect || repaired.Title != "Full page" {
			t.Errorf("the full page %q is %q", repaired.Title, v)
		}
	})
	t.Run("HTTP", func(t *testing.T) {
		open(t, repairCtrl{}, lt.WithWebSocketDisabled())
		run(t, chromedp.SendKeys("textarea", "my text"))
		js(t, `asked=0;fails="once"`)
		save(t, "good")
		waitFor(t, ctx, "the open form", idle+`&&events.length>0`)
		events(t, "done true, success true")
		once(t)
		if text := eval[string](t, ctx, `document.querySelector("textarea").value`); text != "my text" {
			t.Errorf("the other field has %q", text)
		}
		save(t, "good")
		waitFor(t, ctx, "the next answer", idle+`&&events.length===4`)
	})
	t.Run("a row", func(t *testing.T) {
		open(t, repairCtrl{})
		js(t, `fails="once";liveTemplateClient.send({action:"row",data:{i:0}});liveTemplateClient.send({action:"row",data:{i:1}})`)
		page(t, "0||.|a!b!")
		once(t)
	})
	t.Run("a file after the repair", func(t *testing.T) {
		open(t, repairCtrl{})
		js(t, `fails="once"`)
		save(t, "good")
		page(t, "1||.|ab")
		once(t)
		waitFor(t, ctx, "the open form", idle)
		js(t, `events.length=0`)
		mark := stream.mark()
		const choose = `{const d=new DataTransfer();d.items.add(new File(["text"],"a.txt"));document.querySelector("input[type=file]").files=d.files}`
		js(t, choose)
		run(t, chromedp.Click("button[name=send]"))
		waitFor(t, ctx, "the answer", `events.length>0&&document.querySelector("i").textContent==="file"`)
		events(t, "done true, success true")
		if sent := stream.since(mark); (len(sent) == 1 && sent[0].Dir == "to browser") != knowsPageID(t, ctx) {
			t.Errorf("the WebSocket has %d messages: %s", len(sent), quoted(sent))
		}

		// For an older client, the full page of the WebSocket does not have what this answer changes.
		waitFor(t, ctx, "the open form", `!document.querySelector("#file").hasAttribute("aria-busy")`)
		js(t, `events.length=0;asked=0;fails="once";document.querySelector("input[name=n]").value="2";`+choose)
		run(t, chromedp.Click("button[name=send]"))
		waitFor(t, ctx, "the end of the action", `events.length>0`)
		page(t, "1|file2|.|ab")
		once(t)
		events(t, "done true, success true")
	})
	t.Run("it always fails", func(t *testing.T) {
		c := repairCtrl{news: make(chan string, 1)}
		open(t, c)
		js(t, `liveTemplateClient.send({action:"feed"})`)
		page(t, "0|feed|.|ab")
		js(t, `events.length=0;fails="always"`)
		save(t, "good")
		waitFor(t, ctx, "the error", `events.includes("error update_failed")`)
		mark := stream.mark()
		c.news <- "push"
		stream.waitToBrowser(t, mark)
		if got := eval[string](t, ctx, `asked+" "+events.filter(e=>e==="error update_failed").length`); got != "1 1" {
			t.Errorf("after one action and one push: %s requests and errors, want 1 1", got)
		}
		js(t, `fails=""`)
		save(t, "good")
		page(t, "2|push|.|ab")
		waitFor(t, ctx, "the open form", idle)
	})
}

func quoted(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}
