package livetemplate

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/gorilla/websocket"
)

const titlePage = `<!DOCTYPE html><html><head><title>{{if .Unread}}({{.Unread}}) {{end}}{{.Name}}</title></head>` +
	`<body><p>{{.Unread}} unread</p><button name="read">Read</button></body></html>`

type titleState struct {
	Unread int
	Name   string
}

type titleController struct{}

func (titleController) Read(s titleState, _ *Context) (titleState, error) {
	s.Unread = 0
	return s, nil
}

func (titleController) Rename(s titleState, ctx *Context) (titleState, error) {
	s.Name = ctx.GetString("name")
	return s, nil
}

// session returns a per-session clone of a parsed page, as the handler uses.
func titleSession(t *testing.T, page string) *Template {
	t.Helper()
	tmpl, err := New("title")
	if err != nil {
		t.Fatal(err)
	}
	if tmpl, err = tmpl.Parse(page); err != nil {
		t.Fatal(err)
	}
	clone, err := tmpl.Clone()
	if err != nil {
		t.Fatal(err)
	}
	return clone
}

func renderTitle(t *testing.T, tmpl *Template, data any) *string {
	t.Helper()
	title, err := tmpl.executeUpdates(io.Discard, data, nil)
	if err != nil {
		t.Fatal(err)
	}
	return title
}

func titleText(p *string) string {
	if p == nil {
		return "<none>"
	}
	return *p
}

// TestLiveTitle_SentOnlyWhenChanged: the first render of a session and each
// render that changes the title's text carry it; an unchanged title does
// not, and a static title never does.
func TestLiveTitle_SentOnlyWhenChanged(t *testing.T) {
	tmpl := titleSession(t, titlePage)
	for _, step := range []struct {
		data titleState
		want string
	}{
		{titleState{3, "Inbox"}, "(3) Inbox"},
		{titleState{3, "Inbox"}, "<none>"},
		{titleState{0, "Inbox"}, "Inbox"},
		{titleState{0, "Inbox"}, "<none>"},
		{titleState{0, "Mail"}, "Mail"},
	} {
		if got := titleText(renderTitle(t, tmpl, step.data)); got != step.want {
			t.Errorf("%+v: title %q, want %q", step.data, got, step.want)
		}
	}

	static := titleSession(t, `<!DOCTYPE html><html><head><title>Inbox</title></head><body><p>{{.Unread}}</p></body></html>`)
	for _, n := range []int{1, 2} {
		if got := renderTitle(t, static, titleState{Unread: n}); got != nil {
			t.Errorf("a static title was sent: %q", *got)
		}
	}
}

// TestLiveTitle_Escaping: data with markup arrives as the text the browser
// would show, never as markup.
func TestLiveTitle_Escaping(t *testing.T) {
	tmpl := titleSession(t, titlePage)
	if got := titleText(renderTitle(t, tmpl, titleState{Name: `Tom & <Jerry> "x"`})); got != `Tom & <Jerry> "x"` {
		t.Errorf("title %q", got)
	}
}

// TestLiveTitle_BlockFromLayout: a title that a page fills through a block
// of its layout updates like one written in place.
func TestLiveTitle_BlockFromLayout(t *testing.T) {
	fsys := fstest.MapFS{
		"layout.html": {Data: []byte(`<!DOCTYPE html><html><head><title>{{block "title" .}}App{{end}}</title></head><body><p>{{.Name}}</p></body></html>`)},
		"page.html":   {Data: []byte(`{{define "title"}}{{.Unread}} new{{end}}`)},
	}
	base, err := New("layout.html", WithParseFS(fsys, "layout.html", "page.html"))
	if err != nil {
		t.Fatal(err)
	}
	tmpl, err := base.Clone()
	if err != nil {
		t.Fatal(err)
	}
	renderTitle(t, tmpl, titleState{Unread: 1})
	if got := titleText(renderTitle(t, tmpl, titleState{Unread: 2})); got != "2 new" {
		t.Errorf("title %q", got)
	}
}

// TestLiveTitle_OverWebSocket: a new connection's first message carries the
// dynamic title, and an action that changes it sends the new text in the
// update; an action that leaves it alone sends none.
func TestLiveTitle_OverWebSocket(t *testing.T) {
	tmpl, err := New("title")
	if err != nil {
		t.Fatal(err)
	}
	if tmpl, err = tmpl.Parse(titlePage); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(tmpl.Handle(titleController{}, AsState(&titleState{Unread: 3, Name: "Inbox"})))
	t.Cleanup(srv.Close)
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ws.Close() })

	read := func() map[string]json.RawMessage {
		t.Helper()
		if err := ws.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
			t.Fatal(err)
		}
		_, msg, err := ws.ReadMessage()
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]json.RawMessage
		if err := json.Unmarshal(msg, &m); err != nil {
			t.Fatalf("%v: %s", err, msg)
		}
		return m
	}
	if got := string(read()["title"]); got != `"(3) Inbox"` {
		t.Errorf("first message title %s", got)
	}
	for _, step := range []struct {
		msg  map[string]any
		want string
	}{
		{map[string]any{"action": "read"}, `"Inbox"`},
		{map[string]any{"action": "read"}, ``},
		{map[string]any{"action": "rename", "data": map[string]any{"name": "Mail"}}, `"Mail"`},
	} {
		if err := ws.WriteJSON(step.msg); err != nil {
			t.Fatal(err)
		}
		if got := string(read()["title"]); got != step.want {
			t.Errorf("after %v: title %s, want %s", step.msg, got, step.want)
		}
	}
}

// TestLiveTitle_OverHTTP: the client's HTTP actions follow the same rule.
// The page load renders the title, so an action sends it only when it
// changes.
func TestLiveTitle_OverHTTP(t *testing.T) {
	tmpl, err := New("title")
	if err != nil {
		t.Fatal(err)
	}
	if tmpl, err = tmpl.Parse(titlePage); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(tmpl.Handle(titleController{}, AsState(&titleState{Unread: 3, Name: "Inbox"})))
	t.Cleanup(srv.Close)
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar}
	get, err := client.Get(srv.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(get.Body)
	_ = get.Body.Close()
	if !strings.Contains(string(page), "<title>(3) Inbox</title>") {
		t.Fatalf("page: %s", page)
	}
	for _, step := range []struct{ action, want string }{
		{"read", `"Inbox"`},
		{"read", ``},
	} {
		req, err := http.NewRequest(http.MethodPost, srv.URL+"/", strings.NewReader(`{"action":"`+step.action+`"}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		var m map[string]json.RawMessage
		if err := json.Unmarshal(body, &m); err != nil {
			t.Fatalf("%v: %s", err, body)
		}
		if got := string(m["title"]); got != step.want {
			t.Errorf("%s: title %s, want %s (%s)", step.action, got, step.want, body)
		}
	}
}

// TestLiveTitle_HeadOnly: the page title is the one in <head>; an SVG's
// <title> in the body is not taken for it.
func TestLiveTitle_HeadOnly(t *testing.T) {
	tmpl := titleSession(t, `<!DOCTYPE html><html><head><title>{{.Name}}</title></head>`+
		`<body><svg><title>{{.Unread}} icon</title></svg></body></html>`)
	if got := titleText(renderTitle(t, tmpl, titleState{Unread: 1, Name: "Inbox"})); got != "Inbox" {
		t.Errorf("title %q", got)
	}
	if got := renderTitle(t, tmpl, titleState{Unread: 2, Name: "Inbox"}); got != nil {
		t.Errorf("an SVG title change was sent: %q", *got)
	}
}

// TestLiveTitle_UnicodeBeforeHead: text whose lowercase is longer than
// itself, before </head>, does not shift where the head ends.
func TestLiveTitle_UnicodeBeforeHead(t *testing.T) {
	page := `<!DOCTYPE html><html><head><meta name="x" content="İİİİİİİİİİ"><title>{{.Name}}</title></HEAD><body><p>{{.Unread}}</p></body></html>`
	tmpl := titleSession(t, page)
	if got := titleText(renderTitle(t, tmpl, titleState{Name: "İstanbul"})); got != "İstanbul" {
		t.Errorf("title %q", got)
	}
}
