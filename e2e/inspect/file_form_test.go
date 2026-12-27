package inspect

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	lt "github.com/livetemplate/livetemplate"
)

type fileFormState struct {
	Note         string `lvt:"persist"`
	File, Tab    string // without a tag
	Count, Ticks int
}

type fileFormCtrl struct {
	inside, release chan struct{}
	runs            atomic.Int32
}

func (*fileFormCtrl) Mount(s fileFormState, ctx *lt.Context) (fileFormState, error) {
	s.Tab = ctx.GetString("tab")
	return s, nil
}

func (*fileFormCtrl) Inc(s fileFormState, _ *lt.Context) (fileFormState, error) {
	s.Count++
	return s, nil
}

func (c *fileFormCtrl) Slow(s fileFormState, _ *lt.Context) (fileFormState, error) {
	c.inside <- struct{}{}
	<-c.release
	return s, nil
}

func (*fileFormCtrl) Tick(s fileFormState, ctx *lt.Context) (fileFormState, error) {
	lt.Stream(ctx, "ticks", func(ctx context.Context) (<-chan int, error) {
		ticks := make(chan int)
		go func() {
			for i := 1; ; i++ {
				select {
				case ticks <- i:
					time.Sleep(20 * time.Millisecond)
				case <-ctx.Done():
					return
				}
			}
		}()
		return ticks, nil
	}, func(s fileFormState, i int) (fileFormState, error) {
		s.Ticks = i
		return s, nil
	})
	return s, nil
}

func (c *fileFormCtrl) Save(s fileFormState, ctx *lt.Context) (fileFormState, error) {
	c.runs.Add(1)
	note := ctx.GetString("note")
	switch note {
	case "bad":
		return s, lt.FieldError{Field: "note", Message: "not allowed"}
	case "wait":
		c.inside <- struct{}{}
		<-c.release
	case "step":
		if !ctx.Request().URL.Query().Has("step") {
			return s, ctx.Redirect("/?step=2", http.StatusTemporaryRedirect)
		}
	}
	s.Note = note
	for _, f := range ctx.GetCompletedUploads("doc") {
		s.File = f.ClientName
	}
	ctx.SetFlash("ok", "Saved "+note)
	switch note {
	case "other":
		return s, ctx.Redirect("/two", http.StatusSeeOther)
	case "own":
		return s, ctx.Redirect("/?tab=two", http.StatusSeeOther)
	}
	return s, nil
}

const fileFormPage = `<!DOCTYPE html><html><head><title>F</title></head><body>
<p id="note">{{.Note}}</p><p id="file">{{.File}}</p><p id="tab">{{.Tab}}</p><p id="count">{{.Count}}</p><p id="flash">{{.lvt.Flash "ok"}}</p><p id="error">{{.lvt.Error "note"}}</p>
<p id="ticks">{{.Ticks}}</p>
<button name="inc">Inc</button>
<form method="post" enctype="multipart/form-data"><fieldset><input type="file" name="doc"><input name="note"><button name="save">Save</button></fieldset></form>
<script src="/client.js"></script></body></html>`

// TestFileFormInChrome: a form with a file goes over HTTP while the page has a WebSocket. The
// page shows the result, and no later update is wrong, also if one of the two connections
// fails in between. Two attacks found these cases.
func TestFileFormInChrome(t *testing.T) {
	bundle := clientBundle(t)
	c := &fileFormCtrl{inside: make(chan struct{}, 10), release: make(chan struct{}, 10)}
	tmpl, err := lt.New("page", lt.WithParseText(fileFormPage), lt.WithPermissiveOriginCheck(), lt.WithUpload("doc", lt.UploadConfig{MaxFileSize: 1000}))
	if err != nil {
		t.Fatal(err)
	}
	app := tmpl.Handle(c, lt.AsState(&fileFormState{}))
	var posts atomic.Int32
	var holds atomic.Bool // the second half of the next answer to a POST waits for rest
	rest := make(chan struct{}, 1)
	mux := http.NewServeMux()
	serveClient(mux, bundle)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			app.ServeHTTP(w, r)
			return
		}
		posts.Add(1)
		if !holds.Swap(false) {
			app.ServeHTTP(w, r)
			return
		}
		whole := httptest.NewRecorder()
		app.ServeHTTP(whole, r)
		for name, values := range whole.Header() {
			w.Header()[name] = values
		}
		w.WriteHeader(whole.Code)
		body := whole.Body.Bytes()
		_, _ = w.Write(body[:len(body)/2])
		_ = http.NewResponseController(w).Flush()
		<-rest
		_, _ = w.Write(body[len(body)/2:])
	})
	base := serve(t, mux)
	ctx, _ := startTab(t, func() string { return fmt.Sprint("the method ran ", c.runs.Load()) })

	run := func(t *testing.T, actions ...chromedp.Action) {
		t.Helper()
		if err := chromedp.Run(ctx, actions...); err != nil {
			t.Fatal(err)
		}
	}
	const ready = `!!window.liveTemplateClient&&liveTemplateClient.isReady()&&!document.querySelector("[data-lvt-loading=true]")`
	open := func(t *testing.T) {
		t.Helper()
		run(t, chromedp.Navigate(base), chromedp.WaitVisible("button"))
		waitFor(t, ctx, "the client", ready)
	}
	do := func(t *testing.T, js string) {
		t.Helper()
		run(t, chromedp.Evaluate("{"+js+"};0", nil))
	}
	save := func(t *testing.T, note string) {
		t.Helper()
		c.runs.Store(0)
		do(t, `const d=new DataTransfer();d.items.add(new File(["x"],"`+note+`.txt"));document.querySelector("input[type=file]").files=d.files;document.querySelector("input[name=note]").value="`+note+`"`)
		run(t, chromedp.Click("button[name=save]"))
	}
	inside := func(t *testing.T) {
		t.Helper()
		select {
		case <-c.inside:
		case <-time.After(15 * time.Second):
			t.Fatal("the method does not start")
		}
	}
	until := func(t *testing.T, what string, is func() bool) {
		t.Helper()
		for range 1000 {
			if is() {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("%s does not come", what)
	}
	// shows waits for texts, given as id and text, and for the open form.
	shows := func(t *testing.T, texts ...string) {
		t.Helper()
		js := formOpen
		for i := 0; i < len(texts); i += 2 {
			js += fmt.Sprintf(`&&document.querySelector("#%s").textContent===%q`, texts[i], texts[i+1])
		}
		waitFor(t, ctx, js, js)
	}
	dies := `liveTemplateClient.ws.onmessage=()=>{};liveTemplateClient.ws.send=()=>{}` // and nobody hears of it

	t.Run("a dead WebSocket", func(t *testing.T) {
		open(t)
		do(t, dies)
		save(t, "bad")
		shows(t, "error", "not allowed")
		open(t)
		do(t, dies)
		save(t, "good")
		shows(t, "file", "good.txt", "flash", "Saved good", "error", "")
	})
	t.Run("a new WebSocket while the method runs", func(t *testing.T) {
		open(t)
		save(t, "wait")
		inside(t)
		do(t, `const c=liveTemplateClient;window.old=c.ws;c.ws.close();void c.performVisibilityReconnect()`)
		waitFor(t, ctx, "the new WebSocket", `liveTemplateClient.ws!==old&&`+ready)
		c.release <- struct{}{}
		shows(t, "file", "wait.txt", "note", "wait", "flash", "Saved wait")
		run(t, chromedp.Click("button[name=inc]"))
		shows(t, "file", "wait.txt", "count", "1")
	})
	t.Run("the user stops the request", func(t *testing.T) {
		open(t)
		save(t, "wait")
		inside(t)
		do(t, `window.stop()`)
		time.Sleep(200 * time.Millisecond)
		c.release <- struct{}{}
		shows(t, "file", "wait.txt")
	})
	t.Run("a reload while the form waits for a click", func(t *testing.T) {
		open(t)
		do(t, `liveTemplateClient.send({action:"slow"})`)
		inside(t)
		before := posts.Load()
		save(t, "kept")
		until(t, "the request", func() bool { return posts.Load() > before })
		time.Sleep(200 * time.Millisecond) // for the body
		open(t)
		c.release <- struct{}{}
		until(t, "the method", func() bool { return c.runs.Load() > 0 })
		time.Sleep(200 * time.Millisecond) // for the save
		open(t)
		shows(t, "note", "kept")
		if runs := c.runs.Load(); runs != 1 {
			t.Errorf("the method ran %d times", runs)
		}
	})
	t.Run("a slow answer does not stop the page", func(t *testing.T) {
		open(t)
		do(t, `liveTemplateClient.send({action:"tick"})`)
		holds.Store(true)
		save(t, "held")
		for range 5 {
			time.Sleep(200 * time.Millisecond)
			tick := eval[string](t, ctx, `document.querySelector("#ticks").textContent`)
			waitFor(t, ctx, "the next event of the Stream", `document.querySelector("#ticks").textContent!=="`+tick+`"`)
		}
		if file := eval[string](t, ctx, `document.querySelector("#file").textContent`); file != "" {
			t.Errorf("half of the answer shows %q", file)
		}
		rest <- struct{}{}
		shows(t, "file", "held.txt")
	})
	t.Run("a redirect to a different page keeps the flash", func(t *testing.T) {
		open(t)
		save(t, "other")
		waitFor(t, ctx, "the page /two", `location.pathname==="/two"&&`+ready)
		shows(t, "flash", "Saved other")
	})
	t.Run("a redirect to its own page", func(t *testing.T) {
		open(t)
		run(t, chromedp.Click("button[name=inc]"))
		shows(t, "count", "1")
		save(t, "own")
		shows(t, "note", "own", "tab", "two", "count", "0", "file", "", "flash", "Saved own")
		run(t, chromedp.Click("button[name=inc]"))
		shows(t, "note", "own", "tab", "two", "count", "1")
		if address := eval[string](t, ctx, `location.pathname+location.search`); address != "/?tab=two" {
			t.Errorf("the address is %s", address)
		}
	})
	t.Run("a redirect with status 307", func(t *testing.T) {
		open(t)
		save(t, "step")
		shows(t, "file", "step.txt", "note", "step")
		if runs := c.runs.Load(); runs != 2 {
			t.Errorf("the method ran %d times, want one time for each step", runs)
		}
	})
}
