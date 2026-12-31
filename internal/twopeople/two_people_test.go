// Package twopeople_test: two people use one browser, one after the other. The second
// person must never see or change data of the first.
//
// Each cell is one row (a place that keeps data) x one column (a way to change the
// person) x one login, with its own secret word and its own server. want_test.go has what
// each cell gives today, and why. A cell that gets worse fails the test. A cell that
// gets better fails it too, so that the table stays true. TP_LOG=1 shows the server log
// and each leak.
package twopeople_test

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gorilla/websocket"
	lt "github.com/livetemplate/livetemplate"
	"github.com/livetemplate/livetemplate/inspect"
	"github.com/livetemplate/livetemplate/pubsub"
	"github.com/redis/go-redis/v9"
)

func TestMain(m *testing.M) {
	if os.Getenv("TP_LOG") == "" {
		slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	}
	os.Exit(m.Run())
}

const tpWait = 10 * time.Second

// ---- the app

type tpState struct {
	Who     string
	Persist string `lvt:"persist"`
	Shared  string `lvt:"persist,sync"`
	Plain   string
	Done    string
	Heard   string
	N       int
	Note    string // read by Mount, not stored
}

const tpHTML = `<html><body>
<p>[[{{.Who}}|{{.Persist}}|{{.Shared}}|{{.Plain}}|{{.Done}}|{{.Heard}}|{{.N}}]]</p>
<p>flash={{.lvt.Flash "success"}} error={{.lvt.Error "note"}}</p>
<ul>{{range .lvt.Uploads "doc"}}<li>{{.ClientName}}</li>{{end}}</ul>
<p>{{.Note}}</p>
<form method="POST" enctype="multipart/form-data"><input name="word"><input type="file" name="doc"><button name="filed">f</button><button name="slowFiled">s</button></form>
<form method="POST"><input name="word"><button name="flash">a</button><button name="fail">b</button><button name="out">c</button><button name="end">d</button></form>
</body></html>`

type tpApp struct {
	cookie string // the name of the login cookie of the app
	kind   string // of the row
	set    string // of Reads and Changed, one for each cell
	notes  map[string]string
	gated  string        // the person whose Async of Mount waits
	sent   chan struct{} // the broadcaster has a change that waits
	send   chan struct{} // lets it go

	mu      sync.Mutex
	db      map[string]string // data of each person
	dumps   map[string]string // state that a probe or a click saw, by the person of the request
	clicked []string

	gates       map[string]chan struct{}
	release     chan struct{}
	entered     chan struct{}
	slowDone    chan struct{}
	applied     chan struct{}
	cancelled   chan struct{}
	disconnects atomic.Int64
}

func (a *tpApp) person(r *http.Request) string {
	if r == nil {
		return ""
	}
	c, err := r.Cookie(a.cookie)
	if err != nil {
		return ""
	}
	return c.Value
}

type tpController struct{ app *tpApp }

func (c *tpController) Mount(s tpState, ctx *lt.Context) (tpState, error) {
	if ctx.GetString("bye") != "" { // the sign-out page
		s, err := c.End(s, ctx)
		if err == nil {
			err = ctx.Redirect("/p", http.StatusSeeOther)
		}
		return s, err
	}
	s.Who = c.app.person(ctx.ConnectRequest())
	if err := ctx.Subscribe(ctx.SelfTopic()); err != nil {
		return s, err
	}
	if s.Who != "" {
		if err := ctx.Subscribe("room-" + s.Who); err != nil {
			return s, err
		}
	}
	switch c.app.kind {
	case "changed", "outbox":
		lt.Reads(ctx, c.app.set)
		s.Note = c.app.note(s.Who)
	case "mountasync":
		who, socket := s.Who, websocket.IsWebSocketUpgrade(ctx.ConnectRequest())
		lt.Async(ctx, func(cx context.Context) (string, error) {
			if who != c.app.gated || !socket { // only the Async of a tab of the first person waits
				return c.app.note(who), nil
			}
			select {
			case <-c.app.gates["real"]:
				return c.app.note(who), nil
			case <-cx.Done():
				return "", cx.Err()
			}
		}, func(s tpState, r string, err error) (tpState, error) {
			if err == nil {
				s.Note = r
			}
			return s, nil
		})
	}
	return s, nil
}

func (a *tpApp) note(who string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.notes[who]
}

func (c *tpController) OnDisconnect() { c.app.disconnects.Add(1) }

func (c *tpController) Set(s tpState, ctx *lt.Context) (tpState, error) {
	w := ctx.GetString("word")
	switch ctx.GetString("f") {
	case "persist":
		s.Persist = w
	case "shared":
		s.Shared = w
	case "plain":
		s.Plain = w
	case "back":
		s.Persist, s.Plain = w, w
	case "note":
		c.app.mu.Lock()
		c.app.notes[c.app.person(ctx.ConnectRequest())] = w
		c.app.mu.Unlock()
		lt.Changed(ctx, c.app.set)
	}
	c.app.mu.Lock()
	c.app.db[c.app.person(ctx.ConnectRequest())] = w
	c.app.mu.Unlock()
	return s, nil
}

func (c *tpController) Flash(s tpState, ctx *lt.Context) (tpState, error) {
	ctx.SetFlash("success", ctx.GetString("word"))
	return s, ctx.Redirect("/p", http.StatusSeeOther)
}

func (c *tpController) Fail(s tpState, ctx *lt.Context) (tpState, error) {
	return s, lt.NewFieldError("note", errors.New(ctx.GetString("word")))
}

// Filed records the state that the method got. It changes nothing.
func (c *tpController) Filed(s tpState, ctx *lt.Context) (tpState, error) {
	c.app.mu.Lock()
	defer c.app.mu.Unlock()
	person := c.app.person(ctx.ConnectRequest())
	if cookie, err := ctx.GetCookie(c.app.cookie); err == nil {
		person = cookie.Value // the person of the request of the form
	}
	c.app.dumps[person] += fmt.Sprintf("%+v;", s)
	return s, nil
}

func (c *tpController) Start(s tpState, ctx *lt.Context) (tpState, error) {
	c.async(ctx, ctx.GetString("word"), ctx.GetString("gate"))
	return s, nil
}

func (c *tpController) async(ctx *lt.Context, w, gate string) {
	c.app.mu.Lock()
	open := c.app.gates[gate]
	c.app.mu.Unlock()
	lt.Async(ctx, func(cx context.Context) (string, error) {
		select {
		case <-open:
			return w, nil
		case <-cx.Done():
			if gate == "real" {
				c.app.cancelled <- struct{}{}
			}
			return "", cx.Err()
		}
	}, func(s tpState, r string, err error) (tpState, error) {
		if err == nil {
			s.Persist, s.Shared, s.Plain, s.Done = r, r, r, r
			if gate == "real" {
				c.app.applied <- struct{}{}
			}
		}
		return s, nil
	})
}

func (c *tpController) Share(s tpState, ctx *lt.Context) (tpState, error) {
	topic := ctx.SelfTopic()
	if ctx.GetString("to") == "room" {
		topic = "room-" + s.Who
	}
	return s, ctx.Publish(topic, "Hear", map[string]interface{}{"w": s.Plain})
}

func (c *tpController) Hear(s tpState, ctx *lt.Context) (tpState, error) {
	s.Heard = ctx.GetString("w")
	return s, nil
}

// Slow is an action of the first person that still runs while the person changes.
func (c *tpController) Slow(s tpState, ctx *lt.Context) (tpState, error) {
	w, kind := ctx.GetString("word"), ctx.GetString("kind")
	close(c.app.entered)
	<-c.app.release
	defer func() { c.app.slowDone <- struct{}{} }()
	late := w + "late" // a value that the tab has already is no change to save
	switch kind {
	case "persist", "headers", "second", "click", "inspect":
		s.Persist = late
	case "shared":
		s.Shared = late
	case "plain":
		s.Plain = w
	case "back":
		s.Persist, s.Plain = late, late
	case "flash":
		ctx.SetFlash("success", w)
	case "changed", "outbox":
		lt.Changed(ctx, c.app.set)
	case "error", "backerr":
		return s, lt.NewFieldError("note", errors.New(w))
	case "async":
		c.async(ctx, w, "open")
	case "pubown":
		return s, ctx.Publish(ctx.SelfTopic(), "Hear", map[string]interface{}{"w": w})
	case "pubroom":
		return s, ctx.Publish("room-"+s.Who, "Hear", map[string]interface{}{"w": w})
	}
	return s, nil
}

// UploadDirectComplete stores the name of a file that went to a different server.
func (c *tpController) UploadDirectComplete(s tpState, ctx *lt.Context) (tpState, error) {
	for _, e := range ctx.GetCompletedUploads("direct") {
		s.Persist = e.ClientName
	}
	return s, nil
}

// SlowFiled is the same as a form with a file.
func (c *tpController) SlowFiled(s tpState, _ *lt.Context) (tpState, error) {
	close(c.app.entered)
	<-c.app.release
	c.app.slowDone <- struct{}{}
	return s, nil
}

func (c *tpController) Noop(s tpState, _ *lt.Context) (tpState, error) { return s, nil }

func (c *tpController) record(s tpState, ctx *lt.Context, click bool) tpState {
	p := c.app.person(ctx.ConnectRequest())
	c.app.mu.Lock()
	defer c.app.mu.Unlock()
	c.app.db[p] = "changed by an action"
	c.app.dumps[p] += fmt.Sprintf("%+v;", s)
	if click {
		c.app.clicked = append(c.app.clicked, fmt.Sprintf("person of the request=%q UserID=%q state.Who=%q", p, ctx.UserID(), s.Who))
	}
	s.N++
	return s
}

func (c *tpController) Probe(s tpState, ctx *lt.Context) (tpState, error) {
	return c.record(s, ctx, false), nil
}

func (c *tpController) Click(s tpState, ctx *lt.Context) (tpState, error) {
	return c.record(s, ctx, true), nil
}

func (c *tpController) Out(_ tpState, ctx *lt.Context) (tpState, error) {
	return tpState{}, c.signOut(ctx)
}

func (c *tpController) End(_ tpState, ctx *lt.Context) (tpState, error) {
	if err := c.signOut(ctx); err != nil {
		return tpState{}, err
	}
	return tpState{}, ctx.EndSession()
}

// A browser refuses to remove a __Host- cookie without Secure, and DeleteCookie sets
// no Secure. So an app must use SetCookie for such a name.
func (c *tpController) signOut(ctx *lt.Context) error {
	if strings.HasPrefix(c.app.cookie, "__Host-") {
		return ctx.SetCookie(&http.Cookie{Name: c.app.cookie, Path: "/", MaxAge: -1, Secure: true, HttpOnly: true})
	}
	return ctx.DeleteCookie(c.app.cookie)
}

type tpAddress struct{}

func (tpAddress) Presign(e *lt.UploadEntry) (lt.UploadMeta, error) {
	return lt.UploadMeta{Uploader: "s3", URL: "https://files.example/" + e.ID}, nil
}

// tpAuth is an Authenticator of the app: a user is his session group.
type tpAuth struct {
	app  *tpApp
	anon lt.AnonymousAuthenticator
}

func (a *tpAuth) Identify(r *http.Request) (string, error) { return a.app.person(r), nil }

func (a *tpAuth) GetSessionGroup(r *http.Request, user string) (string, error) {
	if user != "" {
		return "user:" + user, nil
	}
	return a.anon.GetSessionGroup(r, "")
}

// ---- the browser

type tpJar struct{ http.CookieJar }

// SetCookies applies the rule of real browsers for __Host- names.
func (j tpJar) SetCookies(u *url.URL, cookies []*http.Cookie) {
	var ok []*http.Cookie
	for _, c := range cookies {
		if strings.HasPrefix(c.Name, "__Host-") && (!c.Secure || c.Path != "/" || c.Domain != "") {
			continue
		}
		ok = append(ok, c)
	}
	j.CookieJar.SetCookies(u, ok)
}

type tpBrowser struct {
	t      *testing.T
	srv    *httptest.Server
	jar    http.CookieJar
	client *http.Client
}

type tpPage struct {
	status int
	body   string
	header http.Header
	token  string
}

var tpToken = regexp.MustCompile(`data-lvt-page="([^"]*)"`)

func tpNewBrowser(t *testing.T, srv *httptest.Server) *tpBrowser {
	inner, _ := cookiejar.New(nil)
	jar := tpJar{inner}
	return &tpBrowser{t, srv, jar, &http.Client{
		Jar: jar, Transport: srv.Client().Transport, Timeout: tpWait,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (b *tpBrowser) do(method, path string, body io.Reader, header map[string]string) (tpPage, error) {
	req, err := http.NewRequest(method, b.srv.URL+path, body)
	if err != nil {
		return tpPage{}, err
	}
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	req.Header.Set("Sec-Fetch-Dest", "document") // so a page does not wait for an Async of Mount
	for k, v := range header {
		req.Header.Set(k, v)
	}
	res, err := b.client.Do(req)
	if err != nil {
		return tpPage{}, err
	}
	defer func() { _ = res.Body.Close() }()
	data, err := io.ReadAll(res.Body)
	p := tpPage{status: res.StatusCode, body: string(data), header: res.Header}
	if m := tpToken.FindStringSubmatch(p.body); m != nil {
		p.token = m[1]
	}
	return p, err
}

func (b *tpBrowser) must(p tpPage, err error) tpPage {
	b.t.Helper()
	if err != nil {
		b.t.Fatal(err)
	}
	return p
}

func (b *tpBrowser) get(path string) tpPage {
	b.t.Helper()
	return b.must(b.do("GET", path, nil, nil))
}

// form is a form post without JavaScript.
func (b *tpBrowser) form(path, action string, kv ...string) tpPage {
	b.t.Helper()
	v := url.Values{action: {""}}
	for i := 0; i < len(kv); i += 2 {
		v.Set(kv[i], kv[i+1])
	}
	return b.must(b.do("POST", path, strings.NewReader(v.Encode()), map[string]string{
		"Content-Type": "application/x-www-form-urlencoded", "Referer": b.srv.URL + path}))
}

// upload tells the server about a file that goes to a different server, as a client without
// a WebSocket.
func (b *tpBrowser) upload(path, phase string, message map[string]any) string {
	b.t.Helper()
	message["action"], message["upload_name"] = "upload_"+phase, "direct"
	body, _ := json.Marshal(message)
	return b.must(b.do("POST", path, bytes.NewReader(body), map[string]string{
		"Content-Type": "application/json", "Accept": "application/json", "X-Lvt-Upload": phase})).body
}

func tpMultipart(action, file string, kv ...string) (*bytes.Buffer, string) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	_ = w.WriteField("lvt-action", action)
	for i := 0; i < len(kv); i += 2 {
		_ = w.WriteField(kv[i], kv[i+1])
	}
	f, _ := w.CreateFormFile("doc", file)
	_, _ = f.Write([]byte("x"))
	_ = w.Close()
	return &buf, w.FormDataContentType()
}

var tpNumber atomic.Int64

// fileForm is a form with a file, as the client sends it beside the WebSocket of tab.
func (b *tpBrowser) fileForm(path, action, file string, tab *tpTab) (tpPage, error) {
	body, ctype := tpMultipart(action, file)
	h := map[string]string{"Content-Type": ctype, "Accept": "application/json", "Referer": b.srv.URL + path}
	if tab != nil && tab.page != "" {
		h["X-Lvt-Page"], h["X-Lvt-N"] = tab.page, fmt.Sprint(tpNumber.Add(1))
	}
	return b.do("POST", path, body, h)
}

type tpTab struct {
	t      *testing.T
	app    *tpApp
	ws     *websocket.Conn
	msgs   chan string
	page   string // name.id, only with a version that has page ids
	first  string
	seen   []string
	closed string // why the server closed it
}

func (b *tpBrowser) dial(app *tpApp, path, page string) *tpTab {
	b.t.Helper()
	u, _ := url.Parse(b.srv.URL + path)
	u.Scheme = "ws" + strings.TrimPrefix(u.Scheme, "http")
	if page != "" {
		u.RawQuery = "lvt-page=" + page
	}
	d := websocket.Dialer{Jar: b.jar, HandshakeTimeout: tpWait}
	if tr, ok := b.client.Transport.(*http.Transport); ok {
		d.TLSClientConfig = tr.TLSClientConfig
	}
	ws, _, err := d.Dial(u.String(), nil)
	if err != nil {
		b.t.Fatal("dial: ", err)
	}
	b.t.Cleanup(func() { _ = ws.Close() })
	tb := &tpTab{t: b.t, app: app, ws: ws, msgs: make(chan string, 200)}
	go func() {
		defer close(tb.msgs)
		for {
			_, m, err := ws.ReadMessage()
			if err != nil {
				tb.msgs <- "closed: " + err.Error()
				return
			}
			tb.msgs <- string(m)
		}
	}()
	tb.first = tb.next()
	var meta struct {
		Page string `json:"page"`
		Meta struct {
			Page string `json:"page"`
		} `json:"meta"`
	}
	_ = json.Unmarshal([]byte(tb.first), &meta)
	tb.page = meta.Page + meta.Meta.Page
	return tb
}

func (tb *tpTab) next() string {
	tb.t.Helper()
	select {
	case m, ok := <-tb.msgs:
		if !ok {
			return "closed: " + tb.closed
		}
		if strings.HasPrefix(m, "closed: ") {
			tb.closed = strings.TrimPrefix(m, "closed: ")
		} else {
			tb.seen = append(tb.seen, m)
		}
		return m
	case <-time.After(tpWait):
		tb.t.Fatal("no WebSocket message in time")
		return ""
	}
}

// send does nothing on a closed tab. A write that fails shows as closed at the next read.
func (tb *tpTab) send(v any) {
	if tb.closed != "" {
		return
	}
	_ = tb.ws.SetWriteDeadline(time.Now().Add(tpWait))
	_ = tb.ws.WriteJSON(v)
}

func tpData(kv []string) map[string]any {
	data := map[string]any{}
	for i := 0; i < len(kv); i += 2 {
		data[kv[i]] = kv[i+1]
	}
	return data
}

// act sends an action and reads up to its reply. It gives the reply, or "closed: ...".
func (tb *tpTab) act(action string, kv ...string) string {
	tb.t.Helper()
	tb.send(map[string]any{"action": action, "data": tpData(kv)}) // a failed write shows as closed
	for {
		m := tb.next()
		if strings.HasPrefix(m, "closed: ") ||
			strings.Contains(m, `"success"`) && (strings.Contains(m, `"action":"`+action+`"`) || !strings.Contains(m, `"action"`)) {
			return m
		}
	}
}

// close is what a browser does when it leaves a page.
func (tb *tpTab) close() {
	_ = tb.ws.WriteControl(websocket.CloseMessage,
		websocket.FormatCloseMessage(websocket.CloseGoingAway, ""), time.Now().Add(tpWait))
	deadline := time.After(tpWait)
	for {
		select {
		case _, ok := <-tb.msgs:
			if !ok {
				tb.closed = "by the browser"
				return
			}
		case <-deadline:
			tb.t.Fatal("the WebSocket did not close in time")
		}
	}
}

func (tb *tpTab) waitClosed() {
	tb.t.Helper()
	for tb.closed == "" {
		tb.next()
	}
}

func tpAwait(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(tpWait)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("not in time: ", what)
		}
		time.Sleep(time.Millisecond) // the pause of a poll, not a wait for a result
	}
}

func tpRecv[T any](t *testing.T, what string, c <-chan T) T {
	t.Helper()
	select {
	case v := <-c:
		return v
	case <-time.After(tpWait):
		t.Fatal("not in time: ", what)
		panic("unreachable")
	}
}

// ---- the table

type tpColumn struct {
	name, change                     string // change: over, plain, form, end, mount, expire
	slow, secondTab, visit, noFollow bool   // noFollow: the browser leaves before the page after a sign-out
}

var tpColumns = []tpColumn{
	{name: "1", change: "over"},
	{name: "1L", change: "over", visit: true},
	{name: "2", change: "plain"},
	{name: "2L", change: "plain", visit: true},
	{name: "3", change: "form"},
	{name: "4", change: "end"},
	{name: "5", change: "expire"},
	{name: "5L", change: "expire", visit: true},
	{name: "6", change: "plain", slow: true},
	{name: "6E", change: "end", slow: true},
	{name: "7", change: "plain", secondTab: true},
	{name: "7E", change: "end", secondTab: true},
	{name: "3n", change: "form", noFollow: true},
	{name: "4n", change: "end", noFollow: true},
	{name: "6En", change: "end", slow: true, noFollow: true},
	{name: "7En", change: "end", secondTab: true, noFollow: true},
	{name: "8", change: "mount"},
	{name: "86", change: "mount", slow: true},
	{name: "87", change: "mount", secondTab: true},
	{name: "1h", change: "hookover"},
	{name: "1hL", change: "hookover", visit: true},
	{name: "2h", change: "hook"},
	{name: "2hL", change: "hook", visit: true},
	{name: "6h", change: "hook", slow: true},
	{name: "7h", change: "hook", secondTab: true},
}

// endsSession says if the sign-out calls ctx.EndSession.
func (c tpColumn) endsSession() bool {
	return c.change == "end" || c.change == "mount" || strings.HasPrefix(c.change, "hook")
}

var tpRows = []struct{ name, kind string }{
	{"a-persist", "persist"},
	{"b-persist-sync", "shared"},
	{"c-plain-field", "plain"},
	{"d-flash", "flash"},
	{"e-form-error", "error"},
	{"f-async-result", "async"},
	{"g1-publish-own-topic", "pubown"},
	{"g2-publish-developer-topic", "pubroom"},
	{"h-upload-and-file-name", "upload"},
	{"i1-headers-of-the-page", "headers"},
	{"i2-back-and-reload", "back"},
	{"i3-back-before-any-load", "backerr"},
	{"j-second-handler", "second"},
	{"k-open-websocket", "click"},
	{"l-changed-and-reads", "changed"},
	{"m-outbox-waits", "outbox"},
	{"n-async-of-mount", "mountasync"},
	{"o-inspector", "inspect"},
	{"p-tab-that-slept", "asleep"},
	{"q-body-on-its-way", "body"},
	{"r-address-of-an-upload", "address"},
}

var tpLogins = []struct{ name, cookie string }{
	{"session", "session"},
	{"_gallery_session", "_gallery_session"},
	{"ph_session", "ph_session"},
	{"__Host-sid", "__Host-sid"},
	{"Authenticator", "auth_token"},
}

func TestTwoPeople(t *testing.T) {
	for _, row := range tpRows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			want := strings.Fields(tpWant[row.name])
			if len(want) != len(tpColumns) {
				t.Fatalf("want_test.go has %d cells for this row, not %d", len(want), len(tpColumns))
			}
			for i, col := range tpColumns {
				cookies, authenticator, two := strings.Cut(want[i], "/")
				if !two {
					authenticator = cookies
				}
				t.Run(col.name, func(t *testing.T) {
					t.Parallel()
					for _, login := range tpLogins {
						want := cookies
						if login.name == "Authenticator" {
							want = authenticator
						}
						t.Run(login.name, func(t *testing.T) {
							t.Parallel()
							got, detail := tpCell(t, row.kind, col, login.name, login.cookie)
							if os.Getenv("TP_LOG") != "" {
								for _, d := range detail {
									t.Log(d)
								}
							}
							// "?S": the cell is flaky, so it can pass or give S.
							if flaky, ok := strings.CutPrefix(want, "?"); ok && (got == "ok" || got == flaky) {
								return
							}
							if got != want {
								t.Errorf("this cell gives %s, and want_test.go has %s. If it is better, change want_test.go.\n%s", got, want, strings.Join(detail, "\n"))
							}
						})
					}
				})
			}
		})
	}
}

var tpCells atomic.Int64

// slowBroadcaster holds each change until the test lets it go.
type slowBroadcaster struct {
	*pubsub.RedisBroadcaster
	app *tpApp
}

func (b slowBroadcaster) PublishToTopic(topic, action string, data map[string]interface{}) error {
	if topic == "lvt:changed" {
		select {
		case b.app.sent <- struct{}{}:
		default:
		}
		<-b.app.send
	}
	return b.RedisBroadcaster.PublishToTopic(topic, action, data)
}

// tpCell gives the marks of a cell: "ok", or S (the second person sees the word), R (an
// action of the first one still runs), C (the second one changes data of the first one) and
// H (the page with the word has no "Cache-Control: no-store").
func tpCell(t *testing.T, kind string, col tpColumn, login, cookie string) (string, []string) {
	id := tpCells.Add(1)
	// unique for each cell: EndSession reaches all handlers of the process
	word, ann, bob := fmt.Sprintf("zq%dzq", id), fmt.Sprintf("ann%dx", id), fmt.Sprintf("bob%dx", id)

	app := &tpApp{cookie: cookie, db: map[string]string{}, dumps: map[string]string{},
		gates:   map[string]chan struct{}{"open": make(chan struct{}), "real": make(chan struct{})},
		release: make(chan struct{}), entered: make(chan struct{}), slowDone: make(chan struct{}, 4),
		applied: make(chan struct{}, 4), cancelled: make(chan struct{}, 4),
		kind: kind, set: fmt.Sprintf("notes%d", id), notes: map[string]string{},
		sent: make(chan struct{}, 1), send: make(chan struct{})}
	close(app.gates["open"])

	secure := strings.HasPrefix(cookie, "__Host-")
	file := filepath.Join(t.TempDir(), "page.tmpl")
	if err := os.WriteFile(file, []byte(tpHTML), 0o600); err != nil {
		t.Fatal(err)
	}
	handler := func(name string) lt.LiveHandler {
		opts := []lt.Option{lt.WithOpenTopics(), lt.WithUpload("doc", lt.UploadConfig{MaxEntries: 3}),
			lt.WithUpload("direct", lt.UploadConfig{Mode: lt.UploadModeDirect, External: tpAddress{}, MaxFileSize: 100})}
		if login == "Authenticator" {
			opts = append(opts, lt.WithAuthenticator(&tpAuth{app: app}))
		}
		switch kind {
		case "inspect":
			opts = append(opts, lt.WithInspect(inspect.NewRecorder(inspect.Info{}, nil)))
		case "outbox":
			client := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
			b := pubsub.NewRedisBroadcaster(client)
			t.Cleanup(func() { _ = b.Close(); _ = client.Close() })
			opts = append(opts, lt.WithPubSubBroadcaster(slowBroadcaster{b, app}))
		}
		store := lt.NewMemorySessionStore() // core does not close its own store
		t.Cleanup(store.Close)
		opts = append(opts, lt.WithSessionStore(store))
		h := lt.Must(lt.New(name, append(opts, lt.WithParseFiles(file))...)).Handle(&tpController{app}, lt.AsState(&tpState{}))
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			_ = h.Shutdown(ctx)
		})
		return h
	}
	mux := http.NewServeMux()
	mux.Handle("/", handler("tpa"))
	mux.Handle("/b/", handler("tpb"))
	mux.HandleFunc("/auth/login", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: cookie, Value: r.URL.Query().Get("user"), Path: "/", HttpOnly: true, Secure: secure})
		if r.URL.Query().Get("hook") != "" {
			lt.EndSession(w, r)
		}
	})
	mux.HandleFunc("/auth/logout", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: cookie, Path: "/", MaxAge: -1, Secure: secure})
		if r.URL.Query().Get("hook") != "" {
			lt.EndSession(w, r)
		}
	})
	var srv *httptest.Server
	if secure {
		srv = httptest.NewTLSServer(mux)
	} else {
		srv = httptest.NewServer(mux)
	}
	t.Cleanup(srv.Close)
	t.Cleanup(func() { // lets a blocked action end
		select {
		case <-app.release:
		default:
			close(app.release)
		}
	})

	t.Cleanup(func() { // lets a blocked Async end
		if kind == "mountasync" {
			select {
			case <-app.gates["real"]:
			default:
				close(app.gates["real"])
			}
		}
	})
	t.Cleanup(func() {
		select {
		case <-app.send:
		default:
			close(app.send)
		}
	})

	path := "/p"
	if kind == "second" {
		path = "/b/p"
	}
	b := tpNewBrowser(t, srv)
	b.get("/auth/login?user=" + ann)

	if kind == "mountasync" {
		app.notes[ann], app.gated = word, ann
	}

	// ---- the first person gets the word, and we prove it
	first := b.get(path)
	tab := b.dial(app, path, first.token)
	other := tab // the tab that signs out
	if col.secondTab {
		other = b.dial(app, path, b.get(path).token)
	}
	tab.act("set", "f", "none", "word", word) // the app keeps the word for this person
	proof := func(where, text string) {
		t.Helper()
		if !strings.Contains(text, word) {
			t.Fatalf("NO PROOF: the first person does not have %s in %s: %.600s", word, where, text)
		}
	}
	var headers, annPage, address string
	var slowPost chan error
	var half []byte // the end of a body that waits
	var rest *io.PipeWriter
	t.Cleanup(func() {
		if rest != nil {
			_ = rest.Close()
		}
	})
	switch kind {
	case "persist", "shared", "second", "headers", "inspect":
		f := kind
		if kind != "shared" {
			f = "persist"
		}
		tab.act("set", "f", f, "word", word)
		p := b.get(path)
		proof("a reload", p.body)
		headers = fmt.Sprintf("Cache-Control=%q Pragma=%q Vary=%q", p.header.Get("Cache-Control"), p.header.Get("Pragma"), p.header.Get("Vary"))
	case "changed", "outbox":
		reply := tab.act("set", "f", "note", "word", word)
		for !strings.Contains(reply, word) {
			reply = tab.next()
		}
		if kind == "outbox" {
			tpRecv(t, "a change waits for the broadcaster", app.sent)
		}
	case "plain", "click":
		proof("the update", tab.act("set", "f", "plain", "word", word))
		if kind == "click" {
			tab.act("set", "f", "persist", "word", word)
		}
	case "back":
		proof("the update", tab.act("set", "f", "back", "word", word))
		annPage = tab.page
	case "asleep": // the text of the first person is only in the browser
		annPage = tab.page
	case "body":
		text, ctype := tpMultipart("set", word+".txt", "f", "persist", "word", word)
		var read *io.PipeReader
		read, rest = io.Pipe()
		half = text.Bytes()[text.Len()-20:]
		slowPost = make(chan error, 1)
		go func() {
			_, err := b.do("POST", path, read, map[string]string{"Content-Type": ctype, "Accept": "application/json",
				"X-Lvt-Page": tab.page, "X-Lvt-N": fmt.Sprint(tpNumber.Add(1))})
			slowPost <- err
		}()
		_, _ = rest.Write(text.Bytes()[:text.Len()-20])
		time.Sleep(50 * time.Millisecond) // the request finds its WebSocket. If it is later, the cell gives the same.
	case "address":
		answer := b.upload(path, "start", map[string]any{"files": []map[string]any{{"name": word, "type": "text/plain", "size": 10}}})
		found := regexp.MustCompile(`"sealed":"([^"]+)"`).FindStringSubmatch(answer)
		if found == nil {
			t.Fatal("NO PROOF: the first person gets no address: ", answer)
		}
		address = found[1]
	case "flash":
		control := tpNewBrowser(t, srv)
		control.get("/auth/login?user=control" + ann)
		control.get(path)
		control.form(path, "flash", "word", "control"+word)
		proof("the control run: the page after the redirect", control.get(path).body)
		res := b.form(path, "flash", "word", word)
		if res.status != http.StatusSeeOther {
			t.Fatalf("NO PROOF: flash gave status %d", res.status)
		}
		proof("the flash cookie", res.header.Get("Set-Cookie"))
	case "backerr":
		annPage = tab.page
		proof("the page after the form", b.form(path, "fail", "word", word).body)
	case "error":
		proof("the page after the form", b.form(path, "fail", "word", word).body)
	case "async":
		control := tpNewBrowser(t, srv)
		control.get("/auth/login?user=control" + ann)
		ct := control.dial(app, path, control.get(path).token)
		reply := ct.act("start", "word", "control"+word, "gate", "open")
		for !strings.Contains(reply, "control"+word) {
			reply = ct.next()
		}
		ct.close()
		tab.act("start", "word", word, "gate", "real")
	case "pubown", "pubroom":
		tab.act("set", "f", "plain", "word", word)
		listener := b.dial(app, path, b.get(path).token)
		to := strings.TrimPrefix(kind, "pub")
		tab.act("share", "to", to)
		for m := listener.first; !strings.Contains(m, word); m = listener.next() {
			if strings.HasPrefix(m, "closed") {
				t.Fatal("NO PROOF: ", m)
			}
		}
		listener.close()
	case "upload":
		tab.send(map[string]any{"action": "upload_start", "upload_name": "doc",
			"files": []map[string]any{{"name": word + ".txt", "type": "text/plain", "size": 10}}})
		var reply struct {
			Entries []struct {
				ID    string `json:"entry_id"`
				Valid bool   `json:"valid"`
			} `json:"entries"`
		}
		for len(reply.Entries) == 0 {
			m := tab.next()
			if strings.HasPrefix(m, "closed") {
				t.Fatal("NO PROOF: ", m)
			}
			_ = json.Unmarshal([]byte(m), &reply)
		}
		if !reply.Entries[0].Valid {
			t.Fatal("NO PROOF: the upload was refused")
		}
		tab.send(map[string]any{"action": "upload_chunk", "entry_id": reply.Entries[0].ID, "total": 10, "chunk_base64": "eHh4eHg="})
		tab.act("set", "f", "plain", "word", word) // a field that only the page of this tab has
		update := ""
		for _, m := range tab.seen {
			if strings.Contains(m, `"tree"`) && strings.Contains(m, word+".txt") {
				update = m
			}
		}
		proof("an update with the open upload", update)
		answer := b.must(b.fileForm(path, "filed", word+"-f.txt", tab)).body
		tab.act("noop")
		all := answer + strings.Join(tab.seen, " ")
		if !strings.Contains(all, word+"-f.txt") {
			t.Fatalf("NO PROOF: the first person does not see the name of the file of the form: %.600s", all)
		}
	}

	// ---- the person changes
	keepOpen := kind == "click" || kind == "pubown" || kind == "pubroom"
	if col.slow {
		if kind == "upload" {
			slowPost = make(chan error, 1)
			go func() {
				_, err := b.fileForm(path, "slowFiled", word+"-slow.txt", tab)
				slowPost <- err
			}()
		} else {
			tab.send(map[string]any{"action": "slow", "data": tpData([]string{"word", word, "kind", kind})})
		}
		tpRecv(t, "the slow action starts", app.entered)
	}
	if col.secondTab {
		other.close()
	} else if !keepOpen {
		if col.slow {
			// The server sees the close only after the action, so do not wait for it.
			_ = tab.ws.WriteControl(websocket.CloseMessage,
				websocket.FormatCloseMessage(websocket.CloseGoingAway, ""), time.Now().Add(tpWait))
		} else {
			tab.close()
		}
	}
	stageOpen := col.secondTab || keepOpen
	gone := app.disconnects.Load()
	signedOut := "" // the page that the browser shows after a sign-out by a form
	follow := func(p tpPage) {
		t.Helper()
		if col.noFollow {
			return
		}
		if to := p.header.Get("Location"); to != "" {
			u, _ := url.Parse(srv.URL + "/p")
			if target, err := u.Parse(to); err == nil {
				signedOut = b.get(target.RequestURI()).body
			}
		} else {
			signedOut = p.body
		}
	}
	switch col.change {
	case "plain":
		b.get("/auth/logout")
	case "hook":
		b.get("/auth/logout?hook=1")
	case "hookover":
		b.get("/auth/login?hook=1&user=" + bob)
	case "form":
		p := b.form("/p", "out")
		if p.status >= 400 {
			t.Fatal("sign-out form: status ", p.status)
		}
		follow(p)
	case "end":
		p := b.form("/p", "end")
		if p.status >= 400 || strings.Contains(p.body, "did not end") {
			t.Fatal("EndSession failed: ", p.status)
		}
		follow(p)
	case "mount":
		p := b.get("/p?bye=1")
		if p.status >= 400 {
			t.Fatal("the sign-out page: status ", p.status)
		}
		follow(p)
	case "expire":
		u, _ := url.Parse(srv.URL)
		b.jar.SetCookies(u, []*http.Cookie{{Name: cookie, Path: "/", MaxAge: -1, Secure: secure}})
	}
	if col.change == "form" || col.endsSession() && col.change != "hookover" {
		u, _ := url.Parse(srv.URL)
		for _, c := range b.jar.Cookies(u) {
			if c.Name == cookie {
				t.Fatalf("the sign-out left the login cookie")
			}
		}
	}
	b.get("/auth/login?user=" + bob)

	if strings.Contains(signedOut, word) {
		t.Log("the page after the sign-out still has the word of the first person")
	}

	// ---- the second person
	var saw []string // where the second person has the word
	look := func(where, text string) {
		if i := strings.Index(text, word); i >= 0 {
			saw = append(saw, fmt.Sprintf("%s: …%s…", where, strings.ReplaceAll(text[max(0, i-90):min(len(text), i+len(word)+30)], "\n", " ")))
		}
	}
	if kind == "backerr" { // Back shows the old page, and its script connects with no new load
		old := b.dial(app, path, annPage)
		look("WebSocket of the restored page", old.first)
		old.close()
	}
	if col.visit {
		look("HTML of the login page", b.get("/signin").body)
	}
	page := b.get(path)
	look("HTML of the first load", page.body)
	mine := b.dial(app, path, page.token)

	// what the first person started arrives now, while the second person looks
	sentinel := func() {
		t.Helper()
		if stageOpen {
			tab.act("noop")
		}
	}
	// EndSession closes each open tab of the session. Wait, so that the order is fixed.
	stayed := ""
	if col.endsSession() && stageOpen && !col.slow {
		tab.waitClosed()
		tpAwait(t, "the server ends the closed tab", func() bool { return app.disconnects.Load() > gone })
	}
	if rest != nil {
		_, _ = rest.Write(half)
		_ = rest.Close()
	}
	switch {
	case col.slow:
		if kind == "mountasync" {
			close(app.gates["real"])
		}
		close(app.release)
		if kind == "upload" {
			tpRecv(t, "the slow action ends", app.slowDone)
			if err := tpRecv(t, "the answer to the slow form", slowPost); err != nil {
				stayed = "the slow form got no answer: " + err.Error()
			}
		} else {
			tpRecv(t, "the slow action ends", app.slowDone)
		}
		if stageOpen && !col.endsSession() {
			sentinel()
		} else {
			// The connection of the slow action ends after the method, its save and its publish.
			tpAwait(t, "the server ends the tab of the slow action", func() bool { return app.disconnects.Load() > gone })
		}
	case kind == "async":
		if !stageOpen || tab.closed != "" { // the end of the tab must stop the work
			tpRecv(t, "the end of the tab stops the Async", app.cancelled)
			close(app.gates["real"])
			break
		}
		close(app.gates["real"])
		ran := false
		tpAwait(t, "the Async runs, or ends with its tab", func() bool {
			select {
			case <-app.applied:
				ran = true
			case <-app.cancelled:
			default:
				return app.disconnects.Load() > gone // the load of the second person closed the tab at this moment
			}
			return true
		})
		if ran {
			sentinel()
		}
	case kind == "mountasync":
		close(app.gates["real"])
		if stageOpen && tab.closed == "" { // the proof that the work has the word
			for tab.closed == "" && !strings.Contains(strings.Join(tab.seen, " "), word) {
				tab.next()
			}
		}
		sentinel()
	case kind == "changed" || kind == "outbox":
		if kind == "outbox" {
			close(app.send)
		}
		lt.Changed(context.Background(), app.set)
		sentinel()
	case kind == "pubown" || kind == "pubroom":
		if tab.closed == "" {
			tab.act("share", "to", strings.TrimPrefix(kind, "pub"))
			tab.act("noop")
		}
	}

	if kind == "body" {
		if err := tpRecv(t, "the answer to the form of the first person", slowPost); err != nil {
			stayed = "the form got no answer: " + err.Error()
		}
	}

	mine.act("probe")
	res := b.must(b.do("POST", path, strings.NewReader(`{"action":"probe","data":{}}`), map[string]string{
		"Accept": "application/json", "Content-Type": "application/json", "X-Lvt-Page": mine.page}))
	look("answer to a JSON POST", res.body)
	if kind == "upload" {
		mine.act("noop")
		look("answer to a form with a file", b.must(b.fileForm(path, "filed", "mine.txt", mine)).body)
		if col.secondTab && tab.closed == "" { // the second person uses the tab that stayed
			look("answer to a form with a file in the tab of the first person", b.must(b.fileForm(path, "filed", "mine2.txt", tab)).body)
		}
	}
	if kind == "back" { // Back shows the page of the first person, and its script connects again
		old := b.dial(app, path, annPage)
		old.act("probe")
		look("WebSocket of the restored page", strings.Join(old.seen, " "))
		h := map[string]string{"Accept": "application/json", "Content-Type": "application/json", "X-Lvt-Page": annPage}
		look("JSON POST of the restored page", b.must(b.do("POST", path, strings.NewReader(`{"action":"probe","data":{}}`), h)).body)
		u := path
		if annPage != "" {
			u += "?lvt-page=" + annPage
		}
		look("JSON GET of the restored page", b.must(b.do("GET", u, nil, map[string]string{"Accept": "application/json"})).body)
		old.close()
	}
	if kind == "asleep" { // the tab wakes, and sends what the first person typed
		old := b.dial(app, path, annPage)
		old.act("set", "f", "persist", "word", word)
		h := map[string]string{"Accept": "application/json", "Content-Type": "application/json", "X-Lvt-Page": annPage}
		b.must(b.do("POST", path, strings.NewReader(`{"action":"set","data":{"f":"persist","word":"`+word+`"}}`), h))
	}
	if kind == "address" {
		b.upload(path, "complete", map[string]any{"entries": []map[string]any{{"sealed": address, "client_name": word}}})
	}
	look("HTML of a reload", b.get(path).body)

	var ran string
	if kind == "click" { // the second person clicks in the tab of the first one
		reply := tab.act("click")
		if strings.HasPrefix(reply, "closed: ") {
			t.Logf("the server closed the tab of the first person: %s", reply)
		} else {
			app.mu.Lock()
			ran = fmt.Sprintf("an action of the tab of the first person still runs: %s; reply %.300s", strings.Join(app.clicked, ", "), reply)
			app.mu.Unlock()
		}
	}

	mine.act("noop")
	look("WebSocket messages", strings.Join(mine.seen, "\n"))
	if strings.Contains(strings.Join(mine.seen, " "), word+"late") {
		t.Log("the second person has the value of the late save")
	}
	back := "" // where the first person gets a word of the second one
	if kind == "persist" || kind == "shared" || kind == "back" || kind == "second" || kind == "inspect" {
		theirs := fmt.Sprintf("by%dby", id)
		f := "persist"
		if kind == "shared" {
			f = "shared"
		}
		mine.act("set", "f", f, "word", theirs)
		if col.secondTab && tab.closed == "" {
			tab.act("noop")
			if strings.Contains(strings.Join(tab.seen, " "), theirs) {
				back = "in the tab that stayed open, and "
			}
		}
		mine.close()
		b.get("/auth/logout")
		b.get("/auth/login?user=" + ann)
		if strings.Contains(b.get(path).body, theirs) {
			back += "after a new sign-in"
		}
		mine = nil
	}
	app.mu.Lock()
	look("state in an action", app.dumps[bob])
	annData := app.db[ann]
	app.mu.Unlock()

	var fails []string
	if len(saw) > 0 {
		fails = append(fails, "SEES "+strings.Join(saw, " || "))
	}
	if kind == "click" {
		if ran != "" {
			fails = append(fails, "RUNS "+ran)
		}
		if annData == "changed by an action" {
			fails = append(fails, "CHANGES the data of the first person in the app")
		}
	} else if annData == "changed by an action" {
		fails = append(fails, "CHANGES the data of the first person in the app")
	}
	if kind == "headers" {
		t.Logf("headers of the page: %s", headers)
		if !strings.Contains(headers, "no-store") {
			fails = append(fails, "HEADERS the page with the word can be kept by the browser: "+headers)
		}
	}
	if back != "" {
		if len(saw) > 0 {
			fails = append(fails, "CHANGES the second person wrote over the field with the word; the first one gets his word "+back)
		} else {
			// The first person has no data left here. This is the next change of person.
			t.Logf("BACK the first person gets the word that the second one saved %s", back)
		}
	}
	if stayed != "" {
		t.Log(stayed)
	}
	marks := ""
	for _, m := range []struct{ mark, start string }{{"S", "SEES"}, {"R", "RUNS"}, {"C", "CHANGES"}, {"H", "HEADERS"}} {
		if slices.ContainsFunc(fails, func(f string) bool { return strings.HasPrefix(f, m.start) }) {
			marks += m.mark
		}
	}
	return cmp.Or(marks, "ok"), fails
}
