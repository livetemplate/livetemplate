package inspect

import (
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	lt "github.com/livetemplate/livetemplate"
)

type photoRow struct{ Name, Photo, Done string }

type photoRows struct {
	Rows []photoRow
	Open string // the row of the form, only on the page
}

type photoCtrl struct {
	mu              sync.Mutex
	db              []photoRow
	inside, release chan struct{}
}

func (c *photoCtrl) Mount(s photoRows, _ *lt.Context) (photoRows, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s.Rows = append([]photoRow(nil), c.db...)
	return s, nil
}

func (*photoCtrl) Open(s photoRows, ctx *lt.Context) (photoRows, error) {
	s.Open = ctx.GetString("row")
	return s, nil
}

// Slow marks each row in the list that the page has.
func (c *photoCtrl) Slow(s photoRows, _ *lt.Context) (photoRows, error) {
	c.inside <- struct{}{}
	<-c.release
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := range s.Rows {
		s.Rows[i].Done = "done"
		c.db[i].Done = "done"
	}
	return s, nil
}

// Save adds the open row, or gives it a photo in the list that the page has.
func (c *photoCtrl) Save(s photoRows, ctx *lt.Context) (photoRows, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := range s.Rows {
		if s.Rows[i].Name == s.Open {
			s.Rows[i].Photo = ctx.GetCompletedUploads("doc")[0].ClientName
			c.db[i].Photo = s.Rows[i].Photo
			return s, nil
		}
	}
	c.db = append(c.db, photoRow{Name: s.Open})
	s.Rows = append(s.Rows, photoRow{Name: s.Open})
	return s, nil
}

const photoRowHTML = `<p data-key="{{.Name}}">{{.Name}} {{.Photo}} {{.Done}}</p>`

const photoPage = `<!DOCTYPE html><html><head><title>P</title></head><body>
{{range .Rows}}` + photoRowHTML + `{{end}}
<div id="heading"><h2>Rows</h2>{{range .Rows}}` + photoRowHTML + `{{end}}</div>
<div id="alone">{{range .Rows}}` + photoRowHTML + `{{end}}</div>
<form method="post" enctype="multipart/form-data"><fieldset><input type="file" name="doc"><button name="save">Save</button></fieldset></form>
<script src="/client.js"></script></body></html>`

// TestPhotoInChrome: a form with a file runs beside a slow click, and both change the rows. Each
// list shows both: one directly in the body, one beside a heading and one that starts empty.
func TestPhotoInChrome(t *testing.T) {
	bundle := clientBundle(t)
	c := &photoCtrl{inside: make(chan struct{}, 10), release: make(chan struct{}, 10)}
	tmpl, err := lt.New("page", lt.WithParseText(photoPage), lt.WithPermissiveOriginCheck(), lt.WithUpload("doc", lt.UploadConfig{MaxFileSize: 1000}))
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	serveClient(mux, bundle)
	mux.Handle("/", tmpl.Handle(c, lt.AsState(&photoRows{})))
	base := serve(t, mux)
	ctx, _ := startTab(t, func() string { c.mu.Lock(); defer c.mu.Unlock(); return fmt.Sprint(c.db) })
	run := func(actions ...chromedp.Action) {
		t.Helper()
		if err := chromedp.Run(ctx, actions...); err != nil {
			t.Fatal(err)
		}
	}
	const ready = `!!window.liveTemplateClient&&liveTemplateClient.isReady()&&!document.querySelector("[data-lvt-loading=true]")`
	run(chromedp.Navigate(base), chromedp.WaitVisible("button"))
	waitFor(t, ctx, "the client", ready)

	shows := func(rows string) {
		t.Helper()
		// The wrapper of core, which has no id, is between the body and the first list.
		for _, parent := range []string{"div:not([id])", "#heading", "#alone"} {
			js := fmt.Sprintf(`[...document.querySelectorAll("%s>p")].map(p=>p.textContent.trim().replace(/ +/g," ")).join(",")===%q`, parent, rows)
			waitFor(t, ctx, fmt.Sprintf("%s in %s", rows, parent), js)
		}
	}
	beside := func(row string) {
		t.Helper()
		run(chromedp.Evaluate(fmt.Sprintf(`{liveTemplateClient.send({action:"open",data:{row:%q}});liveTemplateClient.send({action:"slow"})};0`, row), nil))
		select {
		case <-c.inside:
		case <-time.After(15 * time.Second):
			t.Fatal("the click does not start")
		}
		run(chromedp.Evaluate(fmt.Sprintf(`{const d=new DataTransfer();d.items.add(new File(["x"],"%s.jpg"));document.querySelector("input[type=file]").files=d.files};0`, row), nil),
			chromedp.Click("button[name=save]"))
		time.Sleep(400 * time.Millisecond) // the form runs, because it waits 0.1 seconds for the click
		c.release <- struct{}{}
	}
	beside("ann")
	shows("ann")
	beside("bob")
	shows("ann done,bob")
	beside("ann")
	shows("ann ann.jpg done,bob done")
	beside("bob")
	shows("ann ann.jpg done,bob bob.jpg done")
	run(chromedp.Reload())
	waitFor(t, ctx, "the client", ready)
	shows("ann ann.jpg done,bob bob.jpg done")
}
