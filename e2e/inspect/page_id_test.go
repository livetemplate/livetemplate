package inspect

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	lt "github.com/livetemplate/livetemplate"
)

type pageIDState struct {
	Note  string `lvt:"persist"`
	Count int    // no lvt:"persist": only the connection has it
	File  string
}

// pageIDCtrl keeps how each Mount came.
type pageIDCtrl struct {
	mu    *sync.Mutex
	kinds *[]string
}

func (c pageIDCtrl) Mount(s pageIDState, ctx *lt.Context) (pageIDState, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case ctx.IsInitialMount():
		*c.kinds = append(*c.kinds, "page load")
	case ctx.IsNewConnect():
		*c.kinds = append(*c.kinds, "new")
	case ctx.IsReconnect():
		*c.kinds = append(*c.kinds, "again")
	}
	return s, nil
}

func (c pageIDCtrl) taken() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	kinds := strings.Join(*c.kinds, ", ")
	*c.kinds = nil
	return kinds
}

func (pageIDCtrl) Inc(s pageIDState, _ *lt.Context) (pageIDState, error) {
	s.Count++
	return s, nil
}

func (pageIDCtrl) Save(s pageIDState, ctx *lt.Context) (pageIDState, error) {
	s.Note = ctx.GetString("note")
	for _, f := range ctx.GetCompletedUploads("doc") {
		s.File = f.ClientName
	}
	return s, nil
}

const pageIDPage = `<!DOCTYPE html><html><head><title>P</title></head><body>
<p>{{.Note}}</p><i>{{.Count}}</i><b>{{.File}}</b><button name="inc">Inc</button>
<form method="post" enctype="multipart/form-data"><input type="file" name="doc"><input name="note"><button name="save">Save</button></form>
<a id="two" href="/two">Two</a> <a id="one" href="/">One</a>
<script src="/client.js"></script></body></html>`

// droppedNet is a listener that can lose all its connections and refuse new ones.
type droppedNet struct {
	net.Listener
	mu    sync.Mutex
	down  bool
	conns []net.Conn
}

func (n *droppedNet) Accept() (net.Conn, error) {
	for {
		conn, err := n.Listener.Accept()
		if err != nil {
			return nil, err
		}
		n.mu.Lock()
		down := n.down
		n.conns = append(n.conns, conn)
		n.mu.Unlock()
		if !down {
			return conn, nil
		}
		_ = conn.Close()
	}
}

func (n *droppedNet) set(down bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.down = down
	for _, c := range n.conns {
		_ = c.Close()
	}
	n.conns = nil
}

// TestPageIDInChrome uses a page as a user does: clicks, a file, a link, a break of the
// network and a reload. It works with this client and with one that knows no page id, and
// both give Mount the same kinds.
func TestPageIDInChrome(t *testing.T) {
	bundle := clientBundle(t)
	knowsID := false // set after the first page load
	ctrl := pageIDCtrl{&sync.Mutex{}, &[]string{}}
	var requests struct {
		sync.Mutex
		list []string
	}
	app := newPageIDApp(t, ctrl)
	mux := http.NewServeMux()
	serveClient(mux, bundle)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		requests.Lock()
		if r.URL.Query().Has("lvt-page") || r.Header.Get("X-Lvt-Page") != "" {
			requests.list = append(requests.list, r.Method)
		}
		requests.Unlock()
		app.ServeHTTP(w, r)
	})
	ln, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	wire := &droppedNet{Listener: ln}
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(wire) }()
	t.Cleanup(func() { _ = srv.Close() })

	ctx, _ := startTab(t, func() string { return "Mount since the last step: " + ctrl.taken() })
	run := func(actions ...chromedp.Action) {
		t.Helper()
		if err := chromedp.Run(ctx, actions...); err != nil {
			t.Fatal(err)
		}
	}
	page := func(want string) {
		t.Helper()
		waitFor(t, ctx, want, `["p","i","b"].map(s=>document.querySelector(s).textContent).join("|")===`+fmt.Sprintf("%q", want))
	}
	ready := func() {
		t.Helper()
		waitFor(t, ctx, "the client", `!!window.liveTemplateClient&&liveTemplateClient.isReady()&&!!document.querySelector("form")&&!document.querySelector("[data-lvt-loading=true]")`)
	}
	kinds := func(step, want string) {
		t.Helper()
		if got := ctrl.taken(); got != want {
			t.Errorf("%s: Mount had %q, want %q", step, got, want)
		}
	}
	save := func(note, file string) {
		t.Helper()
		run(chromedp.Evaluate(`{const d=new DataTransfer();d.items.add(new File(["x"],"`+file+`"));const i=document.querySelector("input[type=file]");i.files=d.files;i.dispatchEvent(new Event("change",{bubbles:true}));document.querySelector("input[name=note]").value="`+note+`"}`, nil),
			chromedp.Click("button[name=save]"))
	}
	click := chromedp.Click("button[name=inc]")

	run(chromedp.Navigate(fmt.Sprintf("http://host.docker.internal:%d/", ln.Addr().(*net.TCPAddr).Port)), chromedp.WaitVisible("button"))
	ready()
	knowsID = knowsPageID(t, ctx)
	kinds("a page load", "page load, again")
	run(click)
	page("|1|")

	save("first", "a.txt")
	if knowsID {
		page("first|1|a.txt") // the action had the data of the page
	} else {
		page("first|0|a.txt")
	}
	waitFor(t, ctx, "the open form", `!document.querySelector("form").hasAttribute("aria-busy")`)
	kinds("a file", "")
	run(click)
	waitFor(t, ctx, "the click after the file", `document.querySelector("i").textContent==="2"`)
	save("", "b.txt") // the user empties the field
	waitFor(t, ctx, "the second file", `document.querySelector("b").textContent==="b.txt"&&document.querySelector("p").textContent===""`)
	save("second", "c.txt")
	waitFor(t, ctx, "the third file", `document.querySelector("b").textContent==="c.txt"`)
	ctrl.taken()

	wire.set(true)
	time.Sleep(5 * time.Second)
	wire.set(false)
	page("second|0|")
	ready()
	kinds("a break of 5 s", "again")
	run(click)
	page("second|1|")

	run(chromedp.Reload(), chromedp.WaitVisible("button"))
	ready()
	page("second|0|")
	kinds("a reload with a stored field", "page load, again")

	run(chromedp.Click("#two"))
	waitFor(t, ctx, "the page /two", `location.pathname==="/two"`)
	ready()
	page("|0|")
	kinds("a link", "page load, again")
	run(click)
	page("|1|")
	save("of two", "d.txt")
	waitFor(t, ctx, "the file on /two", `document.querySelector("p").textContent==="of two"`)
	run(chromedp.Click("#one"))
	waitFor(t, ctx, "the page /", `location.pathname==="/"`)
	page("|0|") // a page starts fresh after a visit to a different page
	if address := eval[string](t, ctx, "location.href"); strings.Contains(address, "lvt-page") {
		t.Errorf("the address bar has %s", address)
	}

	requests.Lock()
	defer requests.Unlock()
	if sent := slices.Contains(requests.list, "GET") && slices.Contains(requests.list, "POST"); sent != knowsID {
		t.Errorf("the requests with a page id are %q", requests.list)
	}
}

// knowsPageID says if the client of the open page sends the page id, so that core answers a form with a file
// on the WebSocket.
func knowsPageID(t *testing.T, ctx context.Context) bool {
	t.Helper()
	return eval[bool](t, ctx, `"pageToken" in liveTemplateClient`)
}

func newPageIDApp(t *testing.T, ctrl any) http.Handler {
	t.Helper()
	tmpl, err := lt.New("page", lt.WithParseText(pageIDPage), lt.WithPermissiveOriginCheck(), lt.WithUpload("doc", lt.UploadConfig{MaxFileSize: 1000}))
	if err != nil {
		t.Fatal(err)
	}
	return tmpl.Handle(ctrl, lt.AsState(&pageIDState{}))
}
