package livetemplate

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log/slog"
	"maps"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/livetemplate/livetemplate/internal/send"
	"github.com/livetemplate/livetemplate/internal/session"
)

// These texts are in the plan.
const (
	unknownActionText = "This action does not exist."
	panicText         = "An error occurred. Please try again."
	brokenPage        = "error render " + pageErrorText
	noUploadNow       = "the server cannot take this upload now"
)

// The plan says when the log has a new line, but not the text. The step that
// writes the code chooses it, and changes it here.
const (
	logUnknownAction   = "WARN No method has the name of the action action="
	logPanic           = "ERROR Recovered from a panic call="
	logNoAddress       = "ERROR Failed to get the address of an upload error="
	logResultPublish   = "WARN Publish calls inside the result of an Async or a Stream are ignored"
	logResultAsync     = "WARN Async() calls inside the result of an Async or a Stream are ignored"
	logOnUploadPublish = "WARN Publish calls inside OnUpload are ignored"
	logOnUploadAsync   = "WARN Async() calls inside OnUpload are ignored"
	logOnUploadStream  = "WARN Stream() calls inside OnUpload are ignored"
)

// effects is all that one cause does.
type effects struct {
	ran    []string // the guard and the methods, for this page only
	page   string   // the data of this page afterwards, without empty fields
	errors string   // its field errors afterwards
	answer string   // the status and the headers of the answer over HTTP
	this   []string // the messages to this page
	other  []string // the messages to another page of the same browser
	saved  []string // the values that went to the SessionStore, also from the other page
	log    []string // warnings and errors, in alphabetical order
}

type causeState struct {
	Count  int
	Stored int `lvt:"persist"`
	Synced int `lvt:"persist,sync"`
	Text   string
	Bad    bool
}

const causePage = `<p>{{printf "count=%d" .Count}}</p><p>{{printf "stored=%d" .Stored}}</p><p>{{printf "synced=%d" .Synced}}</p><p>{{printf "text=%s" .Text}}</p>` +
	`<p>{{printf "loading=%t" .lvt.Pending}}</p><p>{{printf "name=%s" (.lvt.Error "name")}}</p><p>{{printf "photo=%s" (.lvt.Error "photo")}}</p>` +
	`<p>{{printf "general=%s" (.lvt.Error "_general")}}</p>` +
	`{{if .Bad}}{{index .Text 99}}{{end}}<p>{{printf "upload=%s" (.lvt.UploadError "photo")}}</p><p>{{printf "flash=%s" (.lvt.Flash "note")}}</p><form><input name="title" required></form>`

// causeApp is the controller, the guard, the SessionStore and the log of one
// case. It keeps what they see.
type causeApp struct {
	mu      sync.Mutex
	ran     []string
	saved   []string
	logged  []string
	stored  *tableStore
	pushes  bool   // away calls Push and not Redirect
	refuse  error  // the answer of the guard
	mount   string // what the next Mount of this page does
	broken  string // see breakNext
	session Session
}

func (a *causeApp) add(list *[]string, line string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	*list = append(*list, line)
}

func (a *causeApp) forget() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.ran, a.saved, a.logged = nil, nil, nil
}

func (a *causeApp) set(refuse error, mount string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.refuse, a.mount = refuse, mount
}

func pageName(ctx *Context) string { return ctx.ConnectRequest().Header.Get("X-Page") }

func (a *causeApp) runs(ctx *Context, what string) {
	if ctx.GroupID() != "browser" {
		what += " without its session group"
	}
	if pageName(ctx) == "this" {
		a.add(&a.ran, what)
	}
}

// errGuardPanics makes the guard panic.
var errGuardPanics = errors.New("the guard panics")

// errGuardAway makes the guard redirect.
var errGuardAway = errors.New("the guard redirects")

func (a *causeApp) Guard(ctx *Context) error {
	a.runs(ctx, "guard "+ctx.Action())
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.refuse == errGuardPanics {
		panic("boom")
	}
	if a.refuse == errGuardAway {
		_, err := a.away(causeState{}, ctx, "away and fail")
		return err
	}
	return a.refuse
}

func (a *causeApp) Identify(*http.Request) (string, error) { return "", nil }

func (a *causeApp) GetSessionGroup(*http.Request, string) (string, error) { return "browser", nil }

func (a *causeApp) Get(ctx context.Context, session, page string) ([]byte, int64, error) {
	a.mu.Lock()
	isSaved := len(a.saved) > 0
	a.mu.Unlock()
	if session == "browser" {
		a.panicIn("Get")
		if isSaved { // a tab sync, and not the read of the save
			a.panicIn("Get after Set")
		}
	}
	return a.stored.Get(ctx, session, page)
}

func (a *causeApp) Set(ctx context.Context, session, page string, data []byte, old, new int64) (bool, error) {
	if session != "browser" {
		return a.stored.Set(ctx, session, page, data, old, new)
	}
	a.panicIn("Set")
	var s causeState
	if err := json.Unmarshal(data, &s); err != nil {
		return false, err
	}
	saved, err := a.stored.Set(ctx, session, page, data, old, new)
	if saved {
		a.add(&a.saved, fmt.Sprintf("stored=%d synced=%d", s.Stored, s.Synced))
	}
	return saved, err
}

// kept gives all data of a session.
func (a *causeApp) kept(session string) (all string) {
	a.stored.mu.Lock()
	defer a.stored.mu.Unlock()
	for key, row := range a.stored.rows {
		if key[0] == session {
			all += row.data
		}
	}
	return all
}

// breakNext makes the next call with this name panic, for example Get of the store.
func (a *causeApp) breakNext(call string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.broken = call
}

func (a *causeApp) panicIn(call string) {
	a.mu.Lock()
	broken := a.broken == call
	if broken {
		a.broken = ""
	}
	a.mu.Unlock()
	if broken {
		panic("boom")
	}
}

func (a *causeApp) Delete(context.Context, string) error { return nil }

func (a *causeApp) List(context.Context) ([]string, error) { return []string{"browser"}, nil }

func (a *causeApp) Enabled(_ context.Context, level slog.Level) bool { return level >= slog.LevelWarn }

func (a *causeApp) Handle(_ context.Context, r slog.Record) error {
	// The clock of a synctest bubble starts in the year 2000. A goroutine that an
	// earlier test left behind has the real time.
	if r.Time.Year() != 2000 {
		return nil
	}
	line := r.Level.String() + " " + r.Message
	r.Attrs(func(attr slog.Attr) bool {
		if attr.Key == "error" || attr.Key == "action" || attr.Key == "call" || attr.Key == "via" {
			line += " " + attr.String()
		}
		return true
	})
	a.add(&a.logged, line)
	return nil
}

func (a *causeApp) WithAttrs([]slog.Attr) slog.Handler { return a }

func (a *causeApp) WithGroup(string) slog.Handler { return a }

func (a *causeApp) Mount(s causeState, ctx *Context) (causeState, error) {
	page := pageName(ctx)
	if err := errors.Join(ctx.Subscribe("all"), ctx.Subscribe("page/"+page)); err != nil {
		return s, err
	}
	a.runs(ctx, "Mount "+ctx.connectKind.String())
	if page != "this" {
		return s, nil
	}
	a.mu.Lock()
	a.session = ctx.Session()
	does := a.mount
	a.mu.Unlock()
	switch does {
	case "away", "away and fail":
		return a.away(s, ctx, does)
	case "everything":
		return a.everything(s, ctx, "mounted")
	case "error":
		s.Count = 99
		return s, NewFieldError("photo", errors.New("Mount failed"))
	case "panic":
		panic("boom")
	case "spoil":
		s.Bad = true
	}
	return s, nil
}

// everything uses each thing that a method can do.
func (a *causeApp) everything(s causeState, ctx *Context, text string) (causeState, error) {
	if ctx.ValidateForm() != nil { // the form needs a title
		a.runs(ctx, "form schema")
	}
	s = change(s, text)
	Async(ctx, soon, func(s causeState, _ string, _ error) (causeState, error) {
		s.Text += " async"
		return s, nil
	})
	Stream(ctx, "events", events, func(s causeState, _ string) (causeState, error) {
		s.Text += " event"
		return s, nil
	})
	return s, ctx.Publish("all", "heard", nil)
}

func change(s causeState, text string) causeState {
	s.Count++
	s.Stored++
	s.Synced++
	s.Text = text
	return s
}

func soon(context.Context) (string, error) {
	time.Sleep(time.Second)
	return "", nil
}

// events gives one event after two seconds.
func events(context.Context) (<-chan string, error) {
	c := make(chan string, 1)
	time.AfterFunc(2*time.Second, func() { c <- "" })
	return c, nil
}

func (a *causeApp) Act(s causeState, ctx *Context) (causeState, error) {
	a.runs(ctx, "Act")
	if ctx.GetString("tab") != ctx.ConnectRequest().URL.Query().Get("tab") {
		a.runs(ctx, "no query of the address")
	}
	return a.everything(s, ctx, "acted")
}

func (a *causeApp) Heard(s causeState, _ *Context) (causeState, error) {
	s.Text = "heard"
	return s, nil
}

func (a *causeApp) Sync(s causeState, _ *Context) (causeState, error) {
	s.Synced++
	return s, nil
}

func (a *causeApp) UploadPhotoComplete(s causeState, ctx *Context) (causeState, error) {
	a.runs(ctx, "UploadPhotoComplete")
	return a.everything(s, ctx, fmt.Sprintf("%d photo", len(ctx.GetCompletedUploads("photo"))))
}

func (a *causeApp) UploadBrokenComplete(s causeState, ctx *Context) (causeState, error) {
	return a.Break(s, ctx)
}

// Break does everything and then fails.
func (a *causeApp) Break(s causeState, ctx *Context) (causeState, error) {
	a.runs(ctx, "Break")
	ctx.SetFlash("note", "try again")
	s, _ = a.everything(s, ctx, "broken")
	return s, NewFieldError("photo", errors.New("no photo"))
}

func (a *causeApp) Boom(s causeState, ctx *Context) (causeState, error) {
	a.runs(ctx, "Boom")
	panic("boom")
}

func (a *causeApp) Abort(s causeState, ctx *Context) (causeState, error) {
	a.runs(ctx, "Abort")
	panic(http.ErrAbortHandler)
}

// OnUpload takes a file of a request, and asks for all work.
func (a *causeApp) OnUpload(p *UploadPart, ctx *Context) error {
	a.runs(ctx, "OnUpload")
	_, err := io.Copy(io.Discard, p)
	p.SetResult("ref")
	_, everythingErr := a.everything(causeState{}, ctx, "")
	return errors.Join(err, everythingErr)
}

func (a *causeApp) Slow(s causeState, _ *Context) (causeState, error) {
	time.Sleep(3500 * time.Millisecond)
	return s, nil
}

// Tell sends an action to all pages of the browser, also to its own.
func (a *causeApp) Tell(s causeState, ctx *Context) (causeState, error) {
	s.Count++
	return s, ctx.Session().TriggerAction("heard", nil)
}

func (a *causeApp) Leave(s causeState, ctx *Context) (causeState, error) {
	return change(s, "left"), errors.Join(ctx.Publish("all", "heard", nil), ctx.Redirect("/next", http.StatusSeeOther))
}

func (a *causeApp) LeaveAndFail(s causeState, ctx *Context) (causeState, error) {
	return change(s, "left"), errors.Join(ctx.Redirect("/next", http.StatusSeeOther), errors.New("too late"))
}

func (a *causeApp) LeaveAndPanic(s causeState, ctx *Context) (causeState, error) {
	if err := ctx.Redirect("/next", http.StatusSeeOther); err != nil {
		return s, err
	}
	panic("boom")
}

func (a *causeApp) SpoilPage(s causeState, _ *Context) (causeState, error) {
	s = change(s, "bad")
	s.Bad = true
	return s, nil
}

func (a *causeApp) RepairPage(s causeState, _ *Context) (causeState, error) {
	s.Bad = false
	return s, nil
}

func (a *causeApp) ShowNameError(s causeState, _ *Context) (causeState, error) {
	return s, NewFieldError("name", errors.New("too short"))
}

// Load starts an Async or a Stream. Its result does what "then" says.
func (a *causeApp) Load(s causeState, ctx *Context) (causeState, error) {
	then := ctx.GetString("then")
	result := func(s causeState, _ string) (causeState, error) {
		switch then {
		case "away", "away and fail":
			return a.away(s, ctx, then)
		case "error":
			return s, errors.New("no result")
		case "panic":
			panic("boom")
		case "spoil":
			return a.SpoilPage(s, ctx)
		}
		Async(ctx, soon, func(s causeState, _ string, _ error) (causeState, error) { panic("not reached") })
		return change(s, "result"), ctx.Publish("all", "heard", nil)
	}
	switch ctx.GetString("from") {
	case "stream":
		Stream(ctx, "events", events, result)
	case "abort":
		Async(ctx, func(ctx context.Context) (string, error) {
			_, _ = soon(ctx)
			panic(http.ErrAbortHandler)
		}, func(s causeState, _ string, err error) (causeState, error) {
			s.Text = err.Error()
			return s, nil
		})
	default:
		Async(ctx, soon, func(s causeState, r string, _ error) (causeState, error) { return result(s, r) })
	}
	return s, nil
}

// causeSocket is the WebSocket of a page. It keeps the messages of the server.
type causeSocket struct {
	in     chan string
	closed chan struct{}
	once   sync.Once
	mu     sync.Mutex
	got    []string
	since  time.Time // of the last take
}

func (s *causeSocket) ReadMessage() (int, []byte, error) {
	select {
	case m := <-s.in:
		return WSTextMessage, []byte(m), nil
	case <-s.closed:
		return 0, nil, &WSCloseError{Code: WSCloseGoingAway}
	}
}

func (s *causeSocket) WriteMessage(kind int, message []byte) error {
	if kind == WSTextMessage {
		s.add(string(message))
	}
	return nil
}

func (s *causeSocket) Close() error {
	s.once.Do(func() { close(s.closed); s.add("closed") })
	return nil
}

func (s *causeSocket) SetReadLimit(int64) {}

func (s *causeSocket) add(message string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if message == string(session.PongMessage) {
		message = fmt.Sprint("pong after ", time.Since(s.since))
	}
	s.got = append(s.got, message)
}

// take gives the messages since the last call.
func (s *causeSocket) take() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	got := s.got
	s.got, s.since = nil, time.Now()
	return got
}

// causeSockets gives each page its own socket.
type causeSockets map[string]*causeSocket

func (c causeSockets) Upgrade(_ http.ResponseWriter, r *http.Request, _ http.Header) (WSConn, error) {
	return c[r.Header.Get("X-Page")], nil
}

// causeBrowser has two pages. The one with the name "this" gets the cause.
type causeBrowser struct {
	*testing.T
	app     *causeApp
	handler LiveHandler
	sockets causeSockets
	answers []string // the bodies over HTTP
	heads   []string // their status and headers
	end     string   // the message that ends the upload of the page
	token   string   // of the page "this", or "" for a client that does not know its page
}

// send gives a message to the socket of a page, and does not wait.
func (b *causeBrowser) send(page, message string) { b.sockets[page].in <- message }

// open connects the socket of a page.
func (b *causeBrowser) open(page string) {
	b.sockets[page] = &causeSocket{in: make(chan string, 8), closed: make(chan struct{})}
	address := "/"
	if page == "this" && b.token != "" {
		address += "?" + pageParam + "=" + b.token
	}
	r := httptest.NewRequest(http.MethodGet, address, nil)
	r.Header = http.Header{"X-Page": {page}, "Connection": {"Upgrade"}, "Upgrade": {"websocket"}, "Sec-Websocket-Version": {"13"}, "Sec-Websocket-Key": {"dGhlIHNhbXBsZSBub25jZQ=="}}
	go b.serve(httptest.NewRecorder(), r)
	synctest.Wait()
}

// serve is net/http, which writes a panic to the log. It returns false after a
// panic: the browser then gets no answer.
func (b *causeBrowser) serve(w http.ResponseWriter, r *http.Request) (answered bool) {
	defer func() {
		if p := recover(); p != nil && p != http.ErrAbortHandler {
			b.app.add(&b.app.logged, fmt.Sprint("net/http: panic serving: ", p))
		}
	}()
	b.handler.ServeHTTP(w, r)
	return true
}

// request sends a request over HTTP. header has pairs of a name and a value. The
// code is 0 if no answer comes.
func (b *causeBrowser) request(method, body string, header ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "/?tab=2", strings.NewReader(body))
	r.Header.Set("X-Page", "this")
	for pair := range slices.Chunk(header, 2) {
		r.Header.Set(pair[0], pair[1])
	}
	w := httptest.NewRecorder()
	if !b.serve(w, r) {
		return &httptest.ResponseRecorder{Body: new(bytes.Buffer)}
	}
	return w
}

// postJSON sends a message as the client does.
func (b *causeBrowser) postJSON(message string, header ...string) *httptest.ResponseRecorder {
	w := b.request(http.MethodPost, message, append(header, "Content-Type", "application/json", "Accept", "application/json")...)
	b.keep(w)
	return w
}

// keep adds an answer to the messages that this page got.
func (b *causeBrowser) keep(w *httptest.ResponseRecorder) {
	b.answers = append(b.answers, strings.TrimSpace(w.Body.String()))
	b.heads = append(b.heads, b.head(w))
}

// head gives the status and the headers of an answer, without the three that each
// answer has.
func (b *causeBrowser) head(w *httptest.ResponseRecorder) string {
	if w.Code == 0 {
		return noAnswer
	}
	header := w.Result().Header
	flash := ""
	if cookies := header["Set-Cookie"]; len(cookies) == 2 && strings.HasPrefix(cookies[1], flashCookieName) {
		flash, _, _ = strings.Cut(cookies[1], ";")
		flash, header["Set-Cookie"] = " "+flash, cookies[:1]
	}
	for name, value := range map[string]string{"Vary": "Accept", "X-Livetemplate-Websocket": "enabled", "Set-Cookie": "livetemplate-id=browser"} {
		if len(header[name]) != 1 || !strings.HasPrefix(header[name][0], value) {
			b.Errorf("the header %s of an answer is %q", name, header[name])
		}
		delete(header, name)
	}
	line := strconv.Itoa(w.Code)
	for _, name := range slices.Sorted(maps.Keys(header)) {
		value := strings.Join(header[name], ",")
		if name == placeHeader { // the first place is random
			value = "n"
		}
		line += fmt.Sprintf(" %s=%s", name, value)
	}
	return line + flash
}

// postForm sends a form as a browser without JavaScript does.
func (b *causeBrowser) postForm(form url.Values) {
	b.keep(b.request(http.MethodPost, form.Encode(), "Content-Type", "application/x-www-form-urlencoded", "Accept", "text/html"))
}

// postFile sends a form with a file, whose field is "scan". Without whole, the
// connection breaks at the end.
func (b *causeBrowser) postFile(accept string, whole bool) {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	file, err := form.CreateFormFile("scan", "cat.png")
	if err == nil {
		_, err = file.Write([]byte("hello"))
	}
	if err := errors.Join(err, form.WriteField("lvt-action", "submit"), form.Close()); err != nil {
		b.Fatal(err)
	}
	if !whole {
		body.Truncate(body.Len() - 10)
	}
	b.keep(b.request(http.MethodPost, body.String(), "Content-Type", form.FormDataContentType(), "Accept", accept))
}

func ping() string {
	return fmt.Sprintf(`{"action":%q,"data":{"wire":%d}}`, actionPing, send.Wire)
}

func action(name string) string { return fmt.Sprintf(`{"action":%q,"n":7}`, name) }

func dialogButton(name string) string { return fmt.Sprintf(`{"action":%q,"n":7,"dialog":true}`, name) }

const (
	startUpload     = `{"action":"upload_start","upload_name":%q,"files":[{"name":"cat.png","type":"image/png","size":5}]}`
	startTwoUploads = `{"action":"upload_start","upload_name":"photo","files":[{"name":"cat.png","type":"image/png","size":5},{"name":"dog.png","type":"image/png","size":5}]}`
)

// startSocketUpload starts a file, and keeps the message that ends it.
func startSocketUpload(field string) func(*causeBrowser) {
	return func(b *causeBrowser) {
		showErrors(b)
		synctest.Wait()
		b.sockets["this"].take()
		b.send("this", fmt.Sprintf(startUpload, field))
		synctest.Wait()
		file := b.givenFile(b.sockets["this"].take()[0])
		b.end = fmt.Sprintf(`{"action":"upload_complete","upload_name":%q,"entry_ids":[%q],"n":7}`, field, file.EntryID)
	}
}

// startHTTPUpload is startSocketUpload for a page without a WebSocket.
func startHTTPUpload(field string) func(*causeBrowser) {
	return func(b *causeBrowser) {
		w := b.postJSON(fmt.Sprintf(startUpload, field), uploadPhaseHeader, "start")
		file := b.givenFile(w.Body.String())
		b.end = fmt.Sprintf(`{"action":"upload_complete","upload_name":%q,"entries":[{"client_name":"cat.png","sealed":%q}]}`, field, file.Sealed)
	}
}

func endSocketUpload(b *causeBrowser) { b.send("this", b.end) }

func endHTTPUpload(b *causeBrowser) { b.postJSON(b.end, uploadPhaseHeader, "complete") }

type causeFile struct {
	Sealed     string
	EntryID    string `json:"entry_id"`
	ClientName string `json:"client_name"`
	Error      string
	External   struct{ URL string }
}

func (b *causeBrowser) givenFile(message string) causeFile {
	b.Helper()
	var start struct{ Entries []causeFile }
	if err := json.Unmarshal([]byte(message), &start); err != nil || len(start.Entries) != 1 {
		b.Fatalf("the start of an upload got %s", message)
	}
	return start.Entries[0]
}

var causeValue = regexp.MustCompile(`<p>(.*?)</p>`)

// readPage gives the data of a page that is HTML or the tree of a message. It
// returns "" for a tree that has only changes.
func readPage(message string) string {
	var values []string
	if m := (causeMessage{}); json.Unmarshal([]byte(message), &m) == nil {
		if m.Tree["s"] == nil {
			return ""
		}
		values = m.values()
	} else {
		for _, value := range causeValue.FindAllStringSubmatch(message, -1) {
			values = append(values, html.UnescapeString(value[1]))
		}
	}
	return strings.Join(slices.DeleteFunc(values, func(v string) bool { return strings.HasSuffix(v, "=") }), " ")
}

type causeMessage struct {
	redirectBody
	Push []send.PushedEvent
	Tree map[string]any
	Meta *struct {
		Success  bool
		NoMethod bool
		Action   string
		Errors   map[string]string
	}
	Type, Code string
	Message    string
	UploadName string `json:"upload_name"`
	Entries    []causeFile
}

// values gives the values of the tree in the order of the page.
func (m causeMessage) values() []string {
	var values []string
	for i := range 20 {
		if v, ok := m.Tree[strconv.Itoa(i)].(string); ok && strings.Contains(v, "=") {
			values = append(values, v)
		}
	}
	return values
}

func listErrors(errs map[string]string) string {
	var list []string
	for _, field := range slices.Sorted(maps.Keys(errs)) {
		list = append(list, field+": "+errs[field])
	}
	return strings.Join(list, ", ")
}

// describe gives a message in one line.
func describe(message string) string {
	var m causeMessage
	if json.Unmarshal([]byte(message), &m) != nil {
		if page := readPage(message); page != "" {
			return "HTML"
		}
		return message
	}
	switch {
	case m.Location != "":
		line := "opens " + m.Location + number(m.Answers)
		if m.Done {
			line += " done"
		}
		if m.Replace {
			line += " replace"
		}
		if m.Flash != "" {
			line += " " + flashCookieName + "=" + m.Flash
		}
		return line
	case m.UploadName != "" && len(m.Entries) == 1:
		if m.Entries[0].Error != "" {
			return fmt.Sprintf("upload %s: %s is refused: %s", m.UploadName, m.Entries[0].ClientName, m.Entries[0].Error)
		}
		return fmt.Sprintf("upload %s: %s", m.UploadName, m.Entries[0].ClientName)
	case m.Tree == nil:
		return strings.Join(strings.Fields(m.Type+" "+m.Code+" "+m.Message+number(m.Answers)), " ")
	}
	events := ""
	for _, e := range m.Push {
		events += fmt.Sprintf(" %s.%s=%v", e.To, e.Event, e.Data)
	}
	line := "push" + number(m.Answers) + ":"
	if m.Meta != nil {
		line = fmt.Sprintf("reply to %q%s:", m.Meta.Action, number(m.Answers))
		if m.Meta.Success != (len(m.Meta.Errors) == 0) {
			line += fmt.Sprintf(" success=%t", m.Meta.Success)
		}
		if m.Meta.NoMethod {
			line += " no method"
		}
		if len(m.Meta.Errors) > 0 {
			line += " {" + listErrors(m.Meta.Errors) + "}"
		}
	}
	if m.Tree["s"] != nil {
		return line + " full page" + events
	}
	return strings.TrimSpace(line+" "+strings.Join(m.values(), " ")) + events
}

func number(n uint64) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprintf(" (n=%d)", n)
}

func describeAll(messages []string) []string {
	var lines []string
	for _, m := range messages {
		lines = append(lines, describe(m))
	}
	return lines
}

// cause is one line of the table.
type cause struct {
	rule   string // of the plan, for the message and for the result
	name   string
	over   string // "socket", "HTTP", "form" without JavaScript, or "HTTP beside a socket"
	opts   []Option
	before func(*causeBrowser) // the page before the cause
	do     func(*causeBrowser)
	want   effects
}

// observe runs the cause in a new app and returns what it does.
func (c cause) observe(t *testing.T) (got effects) {
	app := &causeApp{stored: newTableStore()}
	old := slog.Default()
	slog.SetDefault(slog.New(app))
	defer slog.SetDefault(old)
	b := &causeBrowser{T: t, app: app, sockets: causeSockets{}}
	direct := UploadConfig{Mode: UploadModeDirect, External: uniqueAddress{}}
	opts := append([]Option{
		WithParseText(causePage), WithUpgrader(b.sockets), WithAuthenticator(app), WithSessionStore(app), WithOpenTopics(),
		WithMessageRateLimit(0, 0), WithUpload("photo", direct), WithUpload("broken", direct), WithUpload("silent", direct),
	}, c.opts...)
	b.handler = Must(New("cause", opts...)).Handle(app, AsState(&causeState{}), WithActionGuard(app.Guard))

	b.open("other")
	hasSocket := strings.Contains(c.over, "socket")
	if strings.Contains(c.over, onItsSocket) {
		b.token = pageID("cause", "", "/")
	}
	if hasSocket {
		b.open("this")
	}
	if b.token != "" {
		var first struct{ Page string }
		if err := json.Unmarshal([]byte(b.sockets["this"].take()[0]), &first); err != nil {
			t.Fatal(err)
		}
		b.token = first.Page
	}
	if c.before != nil {
		c.before(b)
		synctest.Wait()
	}
	for _, s := range b.sockets {
		s.take()
	}
	b.answers, b.heads = nil, nil
	app.forget()

	c.do(b)
	time.Sleep(10 * time.Second) // of the bubble: the Async, the Stream and the slow action end
	synctest.Wait()
	app.mu.Lock()
	got.ran, got.saved, got.log = app.ran, app.saved, slices.Sorted(slices.Values(app.logged))
	app.mu.Unlock()
	got.other = describeAll(b.sockets["other"].take())
	got.answer = strings.Join(b.heads, ", ")
	got.this = describeAll(b.answers)
	page := strings.Join(b.answers, "")
	if hasSocket {
		got.this = append(got.this, describeAll(b.sockets["this"].take())...)
		// A pong can come at the same moment as a reply, so the pongs are last.
		slices.SortStableFunc(got.this, func(a, b string) int {
			return cmp.Compare(strings.Count(a, "pong after"), strings.Count(b, "pong after"))
		})
		page = b.ask(action(actionFull))
	}
	got.page = readPage(page)
	var m causeMessage
	if json.Unmarshal([]byte(page), &m) == nil && m.Meta != nil {
		got.errors = listErrors(m.Meta.Errors)
	}
	if got.errors == "_general: "+pageErrorText {
		b.ask(action("repairPage"))
		got.page = readPage(b.ask(action(actionFull)))
	}

	for _, s := range b.sockets {
		_ = s.Close()
	}
	if err := b.handler.Shutdown(context.Background()); err != nil {
		t.Error(err)
	}
	return got
}

// ask sends a message to this page and returns the answer, or "" if the page is
// closed.
func (b *causeBrowser) ask(message string) string {
	select {
	case <-b.sockets["this"].closed:
		return ""
	default:
	}
	b.send("this", message)
	synctest.Wait()
	return strings.Join(b.sockets["this"].take(), "")
}

func TestEachCause(t *testing.T) {
	t.Chdir(t.TempDir()) // for .uploads
	for _, c := range eachCause() {
		t.Run(strings.ReplaceAll(strings.TrimSpace(c.rule+" "+c.name+" over "+c.over), " ", "_"), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				seen := c.observe(t)
				if len(c.want.saved) == 2 && len(seen.saved) == 1 { // two pages that save at once need only one Set
					c.want.saved = slices.Compact(c.want.saved)
				}
				got, want := reflect.ValueOf(seen), reflect.ValueOf(c.want)
				for i := range got.NumField() {
					g, w := got.Field(i), want.Field(i)
					if g.Kind() == reflect.String {
						if g.String() != w.String() {
							t.Errorf("%s:\n got %q\nwant %q", got.Type().Field(i).Name, g, w)
						}
						continue
					}
					if gl, wl := lines(g), lines(w); gl != wl {
						t.Errorf("%s:\n got\n%s\nwant\n%s", got.Type().Field(i).Name, gl, wl)
					}
				}
			})
		})
	}
}

// lines gives each line that is not empty.
func lines(list reflect.Value) string {
	var b strings.Builder
	for i := range list.Len() {
		if line := list.Index(i).String(); line != "" {
			fmt.Fprintf(&b, "\t%s\n", line)
		}
	}
	return b.String()
}

// showErrors puts the errors of a form and of an upload on this page.
func showErrors(b *causeBrowser) {
	b.send("this", action("showNameError"))
	b.send("this", `{"action":"upload_complete","upload_name":"photo","entry_ids":["gone"]}`)
}

func onSocket(message string) func(*causeBrowser) {
	return func(b *causeBrowser) { b.send("this", message) }
}

func overHTTP(message string) func(*causeBrowser) {
	return func(b *causeBrowser) { b.postJSON(message) }
}

const onItsSocket = "HTTP on its socket"

// besideSocket sends an action as the client does for a form with a file: the page has a
// WebSocket, which gets the result.
func besideSocket(message string) func(*causeBrowser) {
	return func(b *causeBrowser) { b.postJSON(message, pageHeader, b.token, numberHeader, "7") }
}

func asForm(name string) func(*causeBrowser) {
	return func(b *causeBrowser) { b.postForm(url.Values{"lvt-action": {name}}) }
}

func published(name string) func(*causeBrowser) {
	return func(b *causeBrowser) {
		if err := b.handler.Publish("page/this", name, nil); err != nil {
			b.Error(err)
		}
	}
}

// refused makes the guard say no.
func refused(err error, do func(*causeBrowser)) func(*causeBrowser) {
	return func(b *causeBrowser) {
		b.app.set(err, "")
		do(b)
	}
}

// mounts chooses what Mount does for the cause.
func mounts(does string, do func(*causeBrowser)) func(*causeBrowser) {
	return func(b *causeBrowser) {
		b.app.set(nil, does)
		do(b)
	}
}

func remount(b *causeBrowser) {
	if err := b.handler.Remount("page/this"); err != nil {
		b.Error(err)
	}
}

func load(from, then string) func(*causeBrowser) {
	return onSocket(fmt.Sprintf(`{"action":"load","n":5,"data":{"from":%q,"then":%q}}`, from, then))
}

// loading starts an Async or a Stream, and then shows the errors.
func loading(from, then string) func(*causeBrowser) {
	return func(b *causeBrowser) {
		load(from, then)(b)
		synctest.Wait()
		showErrors(b)
	}
}

func nothingMore(*causeBrowser) {}

func showNameError(b *causeBrowser) { b.send("this", action("showNameError")) }

func brokenStore(method string, do func(*causeBrowser)) func(*causeBrowser) {
	return func(b *causeBrowser) {
		b.app.breakNext(method)
		do(b)
	}
}

// startOverHTTP asks for an upload on a page without a WebSocket.
func startOverHTTP(message string) func(*causeBrowser) {
	return func(b *causeBrowser) { b.postJSON(message, uploadPhaseHeader, "start") }
}

func withFile(accept string) func(*causeBrowser) {
	return func(b *causeBrowser) { b.postFile(accept, true) }
}

func withHalfAFile(accept string) func(*causeBrowser) {
	return func(b *causeBrowser) { b.postFile(accept, false) }
}

// noAddress is a store that gives no address for a direct upload.
type noAddress struct{ err error }

func (n noAddress) Presign(*UploadEntry) (UploadMeta, error) { return UploadMeta{}, n.err }

func withoutAddress(err error) []Option {
	return []Option{WithUpload("photo", UploadConfig{Mode: UploadModeDirect, External: noAddress{err}})}
}

var (
	oneMessage = []Option{WithMessageRateLimit(1, 1)}
	streamed   = []Option{WithUpload("scan", UploadConfig{Mode: UploadModeProxied})}
	onlyPDF    = []Option{WithUpload("scan", UploadConfig{Mode: UploadModeProxied, Accept: []string{".pdf"}})}
)

// The page before the cause: the first values, and the errors of showErrors.
const (
	firstValues   = "count=0 stored=0 synced=0 loading=false"
	lostFile      = "the file did not arrive complete, upload it again"
	shownErrors   = " name=too short photo=" + lostFile
	errorList     = "name: too short, photo: " + lostFile
	noContext     = "HTTP methods require HTTP context (not available in WebSocket actions)"
	tooMany       = "{_rate_limit: Too many requests. Please slow down.}"
	unreadable    = "failed to parse action: skipThreeBytes: expect ull, error found in #2 byte of ...|nonsense|..., bigger context ...|nonsense|..."
	templateError = `error=template: cause:1:348: executing "cause" at <index .Text 99>: error calling index: index out of range: 99`
	wrongType     = "type: file type not accepted (file: cat.png, type: image/png, allowed: [.pdf])"
	undeclared    = `nosuch: upload "nosuch" not configured`
	mountFailed   = "Failed to initialize application state"

	logStreamInPost  = "WARN Stream() calls are ignored in an action over HTTP, because the page has no WebSocket action="
	logAsyncInPush   = "WARN Async() calls inside a dispatched action are ignored (Async is only supported inside action handlers) action="
	logPublishInPush = "ERROR Publish calls inside a dispatched action are ignored (prevents broadcast storms) action="
	logServesPanic   = "net/http: panic serving: boom"
	logUploadStart   = "WARN Upload action error error="
	mountOfPost      = "Mount action"
)

// The status and the headers of an answer over HTTP.
const (
	noAnswer       = "no answer"
	resultOnSocket = "(n=7)" // the answer has the update
	jsonReply      = "200 Cache-Control=no-store Content-Type=application/json"
	placedReply    = jsonReply + " X-Lvt-Place=n"
	toNextPage     = "200 Cache-Control=no-store Content-Type=application/json X-Lvt-Done=1 X-Lvt-Location=/next" // the client goes there
	htmlPage       = "200 Content-Type=text/html; charset=utf-8"
	backToPage     = "303 Location=./?tab=2"
	nextPage       = " Location=/next"
	noStore        = " Cache-Control=no-store" // for the client
	plainText      = " Content-Type=text/plain; charset=utf-8 X-Content-Type-Options=nosniff"
)

// eachCause is the table. The rules m and r are in the plan. One fault of today shows in many lines, and a later
// phase repairs it: the page that hears a Publish saves its old "stored" again (Phase C).
func eachCause() []cause {
	generalError := func(text string) string { return firstValues + " general=" + text }
	replyWithError := func(action, text string) string {
		return fmt.Sprintf("reply to %q (n=7): {_general: %s} name= photo= general=%s", action, text, text)
	}
	refusal := func(field, text string) string {
		return fmt.Sprintf("upload %s: cat.png is refused: %s", field, text)
	}
	wrongFormFile := "scan: file type not accepted (file: cat.png, type: application/octet-stream, allowed: [.pdf])"
	table := []cause{
		// An action.
		{rule: "m7 r6", name: "action", over: "socket", before: showErrors, do: onSocket(action("act")), want: effects{
			ran:   []string{"guard act", "Act", "form schema"},
			page:  "count=1 stored=1 synced=1 text=acted async event loading=false",
			this:  []string{`reply to "act" (n=7): count=1 stored=1 synced=1 text=acted loading=true name= photo=`, "push (n=7): text=acted async loading=false", "push (n=7): text=acted async event"},
			other: []string{"push: synced=1", "push: text=heard"},
			saved: []string{"stored=1 synced=1"},
		}},
		{rule: "m7 r6", name: "action", over: "HTTP", do: overHTTP(action("act")), want: effects{
			ran:    []string{mountOfPost, "guard act", "Act", "form schema"},
			page:   "count=1 stored=1 synced=1 text=acted async loading=false",
			answer: jsonReply,
			this:   []string{`reply to "act": full page`},
			other:  []string{"push: synced=1", "push: text=heard"},
			saved:  []string{"stored=1 synced=1"},
			log:    []string{logStreamInPost + "act"},
		}},
		// The action runs on the page of the WebSocket.
		{rule: "m7 r6", name: "action", over: onItsSocket, before: showErrors, do: besideSocket(action("act")), want: effects{
			ran:    []string{mountOfPost, "guard act", "Act", "form schema"},
			page:   "count=1 stored=1 synced=1 text=acted async event loading=false",
			answer: placedReply,
			this:   []string{`reply to "act" (n=7): count=1 stored=1 synced=1 text=acted loading=true name= photo=`, resultOnSocket, "push (n=7): text=acted async loading=false", "push (n=7): text=acted async event"},
			other:  []string{"push: synced=1", "push: text=heard"},
			saved:  []string{"stored=1 synced=1"},
		}},
		{rule: "m7 r6", name: "Redirect", over: onItsSocket, before: showErrors, do: besideSocket(action("leave")), want: effects{
			ran:    []string{mountOfPost, "guard leave"},
			page:   "count=1 stored=1 synced=1 text=left loading=false",
			answer: toNextPage,
			this:   []string{"opens /next done"},
			other:  []string{"push: synced=1", "push: text=heard"},
			saved:  []string{"stored=1 synced=1"},
		}},
		{rule: "m7 r3", name: "refused action", over: onItsSocket, before: showErrors, do: refused(errors.New("not you"), besideSocket(action("act"))), want: effects{
			ran:    []string{mountOfPost, "guard act"},
			page:   generalError("not you"),
			errors: "_general: not you",
			answer: placedReply,
			this:   []string{replyWithError("act", "not you"), resultOnSocket},
		}},
		{rule: "m7 r5", name: "panic", over: onItsSocket, before: showErrors, do: besideSocket(action("boom")), want: effects{
			ran:    []string{mountOfPost, "guard boom", "Boom"},
			page:   generalError(panicText),
			errors: "_general: " + panicText,
			answer: placedReply,
			this:   []string{replyWithError("boom", panicText), resultOnSocket},
			log:    []string{logPanic + "boom"},
		}},
		{rule: "m7 r5", name: "http.ErrAbortHandler", over: onItsSocket, before: showErrors, do: besideSocket(action("abort")), want: effects{
			ran:    []string{mountOfPost, "guard abort", "Abort"},
			page:   firstValues,
			answer: noAnswer,
		}},
		// Client 0.39.8 does not say which WebSocket is of its page. So the page gets its own
		// tab sync and its own Publish.
		{rule: "m7 r6", name: "action", over: "HTTP beside a socket", before: showErrors, do: overHTTP(action("act")), want: effects{
			ran:    []string{mountOfPost, "guard act", "Act", "form schema", "Mount reconnect"},
			page:   "count=0 stored=0 synced=1 text=heard loading=false" + shownErrors,
			errors: errorList,
			answer: jsonReply,
			this:   []string{`reply to "act": full page`, "push: synced=1", "push: text=heard"},
			other:  []string{"push: synced=1", "push: text=heard"},
			saved:  []string{"stored=1 synced=1"},
			log:    []string{logStreamInPost + "act"},
		}},
		{rule: "m7 r6", name: "action", over: "form", do: asForm("act"), want: effects{
			ran:    []string{mountOfPost, "guard act", "Act", "form schema"},
			answer: backToPage,
			other:  []string{"push: synced=1", "push: text=heard"},
			saved:  []string{"stored=1 synced=1"},
			log:    []string{logStreamInPost + "act"},
		}},
		{rule: "m7 r6", name: "action that calls TriggerAction", over: "socket", before: showErrors, do: onSocket(action("tell")), want: effects{
			ran:   []string{"guard tell"},
			page:  "count=1 stored=0 synced=0 text=heard loading=false",
			this:  []string{`reply to "tell" (n=7): count=1 name= photo=`, "push (n=7): text=heard"},
			other: []string{"push: text=heard"},
		}},
		// The page says "loading" as long as the work runs.
		{rule: "m7 r2", name: "action during an Async", over: "socket", before: load("async", "error"), do: onSocket(action("submit")), want: effects{
			page:   generalError("no result"),
			errors: "_general: no result",
			this: []string{
				`reply to "submit" (n=7):`,
				"push (n=5): loading=false general=no result",
			},
			log: []string{"WARN Async apply failed error=no result"},
		}},

		// An action without a method. "submit" stays without an error.
		{rule: "m7 r1", name: "unknown action", over: "socket", before: showErrors, do: onSocket(action("nosuch")), want: effects{
			page:   generalError(unknownActionText),
			errors: "_general: " + unknownActionText,
			this:   []string{replyWithError("nosuch", unknownActionText)},
			log:    []string{logUnknownAction + "nosuch"},
		}},
		{rule: "m7 r1", name: "unknown action", over: "HTTP", do: overHTTP(action("nosuch")), want: effects{
			ran:    []string{mountOfPost},
			page:   generalError(unknownActionText),
			errors: "_general: " + unknownActionText,
			answer: jsonReply,
			this:   []string{`reply to "nosuch": {_general: ` + unknownActionText + "} full page"},
			log:    []string{logUnknownAction + "nosuch"},
		}},
		{rule: "m7 r1", name: "unknown action", over: "form", do: asForm("nosuch"), want: effects{
			ran:    []string{mountOfPost},
			page:   generalError(unknownActionText),
			answer: htmlPage,
			this:   []string{"HTML"},
			log:    []string{logUnknownAction + "nosuch"},
		}},
		{rule: "m7 r2", name: "submit without a method", over: "socket", before: showErrors, do: onSocket(action("submit")), want: effects{
			page: firstValues,
			this: []string{`reply to "submit" (n=7): name= photo=`},
		}},
		{rule: "m7 r2", name: "submit without a method", over: "HTTP", do: overHTTP(action("submit")), want: effects{
			ran:    []string{mountOfPost},
			page:   firstValues,
			answer: jsonReply,
			this:   []string{`reply to "submit": full page`},
		}},
		{rule: "m7 r2", name: "submit without a method", over: "form", do: asForm(""), want: effects{
			ran:    []string{mountOfPost},
			answer: backToPage,
		}},
		// Only a form post without a name gets "submit".
		{rule: "m7 r1", name: "action without a name", over: "socket", before: showErrors, do: onSocket(action("")), want: effects{
			page:   generalError(unknownActionText),
			errors: "_general: " + unknownActionText,
			this:   []string{replyWithError("", unknownActionText)},
			log:    []string{logUnknownAction},
		}},
		{rule: "m7 r1", name: "action without a name", over: "HTTP", do: overHTTP(action("")), want: effects{
			ran:    []string{mountOfPost},
			page:   generalError(unknownActionText),
			errors: "_general: " + unknownActionText,
			answer: jsonReply,
			this:   []string{`reply to "": {_general: ` + unknownActionText + "} full page"},
			log:    []string{logUnknownAction},
		}},

		// A button of <form method="dialog"> needs no method. The page keeps its errors, and
		// the update has no record.
		{name: "dialog button without a method", over: "socket", before: showErrors, do: onSocket(dialogButton("nosuch")), want: effects{
			page:   firstValues + shownErrors,
			errors: errorList,
			this:   []string{`reply to "nosuch" (n=7): no method`},
		}},
		{name: "dialog button without a method", over: "HTTP", do: overHTTP(dialogButton("nosuch")), want: effects{
			ran:    []string{mountOfPost},
			answer: jsonReply,
			this:   []string{`reply to "nosuch": no method`},
		}},
		// The client says it in a header for a form with a file.
		{name: "dialog button without a method", over: onItsSocket, before: showErrors, do: func(b *causeBrowser) {
			b.postJSON(action("nosuch"), pageHeader, b.token, numberHeader, "7", "X-Lvt-Dialog", "1")
		}, want: effects{
			ran:    []string{mountOfPost},
			page:   firstValues + shownErrors,
			errors: errorList,
			answer: placedReply,
			this:   []string{`reply to "nosuch" (n=7): no method`, resultOnSocket},
		}},
		{rule: "m7 r5", name: "dialog button with a method", over: "socket", do: onSocket(dialogButton("showNameError")), want: effects{
			ran:    []string{"guard showNameError"},
			page:   firstValues + " name=too short",
			errors: "name: too short",
			this:   []string{`reply to "showNameError" (n=7): {name: too short} name=too short`},
		}},

		// An action that fails. Nothing that it asked for happens.
		{rule: "m7 r5", name: "action with an error", over: "socket", before: showErrors, do: onSocket(action("break")), want: effects{
			ran:    []string{"guard break", "Break", "form schema"},
			page:   firstValues + " photo=no photo flash=try again",
			errors: "photo: no photo",
			this: []string{
				`reply to "break" (n=7): {photo: no photo} name= photo=no photo flash=try again`,
			},
		}},
		{rule: "m7 r5", name: "action with an error", over: "HTTP", do: overHTTP(action("break")), want: effects{
			ran:    []string{mountOfPost, "guard break", "Break", "form schema"},
			page:   firstValues + " photo=no photo flash=try again",
			errors: "photo: no photo",
			answer: jsonReply,
			this:   []string{`reply to "break": {photo: no photo} full page`},
		}},
		{rule: "m7 r5", name: "action with an error", over: "form", do: asForm("break"), want: effects{
			ran:    []string{mountOfPost, "guard break", "Break", "form schema"},
			page:   firstValues + " photo=no photo flash=try again",
			answer: htmlPage,
			this:   []string{"HTML"},
		}},
		{rule: "m7 r5", name: "panic", over: "socket", before: showErrors, do: onSocket(action("boom")), want: effects{
			ran:    []string{"guard boom", "Boom"},
			page:   generalError(panicText),
			errors: "_general: " + panicText,
			this:   []string{replyWithError("boom", panicText)},
			log:    []string{logPanic + "boom"},
		}},
		{rule: "m7 r5", name: "panic", over: "HTTP", do: overHTTP(action("boom")), want: effects{
			ran:    []string{mountOfPost, "guard boom", "Boom"},
			page:   generalError(panicText),
			errors: "_general: " + panicText,
			answer: jsonReply,
			this:   []string{`reply to "boom": {_general: ` + panicText + "} full page"},
			log:    []string{logPanic + "boom"},
		}},
		{rule: "m7 r5", name: "panic", over: "form", do: asForm("boom"), want: effects{
			ran:    []string{mountOfPost, "guard boom", "Boom"},
			page:   generalError(panicText),
			answer: "500 Content-Type=text/html; charset=utf-8",
			this:   []string{"HTML"},
			log:    []string{logPanic + "boom"},
		}},
		// It tells net/http to give no answer. On a WebSocket it is a panic like all
		// others.
		{rule: "m7 r5", name: "panic with http.ErrAbortHandler", over: "socket", before: showErrors, do: onSocket(action("abort")), want: effects{
			ran:    []string{"guard abort", "Abort"},
			page:   generalError(panicText),
			errors: "_general: " + panicText,
			this:   []string{replyWithError("abort", panicText)},
			log:    []string{logPanic + "abort"},
		}},
		{rule: "m7 r5", name: "panic with http.ErrAbortHandler", over: "HTTP", do: overHTTP(action("abort")), want: effects{
			ran:    []string{mountOfPost, "guard abort", "Abort"},
			answer: noAnswer,
		}},
		{rule: "m7 r5", name: "panic with http.ErrAbortHandler", over: "form", do: asForm("abort"), want: effects{
			ran:    []string{mountOfPost, "guard abort", "Abort"},
			answer: noAnswer,
		}},
		// The same as an error of the store: the action worked, and no other page hears
		// of the change.
		{rule: "m7 r6", name: "panic of the store", over: "socket", before: showErrors, do: brokenStore("Set", onSocket(action("sync"))), want: effects{
			ran:  []string{"guard sync"},
			page: "count=0 stored=0 synced=1 loading=false",
			this: []string{`reply to "sync" (n=7): synced=1 name= photo=`},
			log:  []string{logPanic + "SessionStore.Set"},
		}},
		{rule: "m7 r6", name: "panic of the store", over: "HTTP", do: brokenStore("Set", overHTTP(action("sync"))), want: effects{
			ran:    []string{mountOfPost, "guard sync"},
			page:   "count=0 stored=0 synced=1 loading=false",
			answer: jsonReply,
			this:   []string{`reply to "sync": full page`},
			log:    []string{logPanic + "SessionStore.Set"},
		}},
		// Core does not know what the store has, so nothing runs and nothing is saved.
		{rule: "", name: "panic of the store before the action", over: "HTTP", do: brokenStore("Get", overHTTP(action("act"))), want: effects{
			answer: "500" + noStore + plainText,
			this:   []string{panicText},
			log:    []string{logPanic + "SessionStore.Get"},
		}},
		{rule: "", name: "panic of the store before the action", over: "form", do: brokenStore("Get", asForm("act")), want: effects{
			answer: "500" + plainText,
			this:   []string{panicText},
			log:    []string{logPanic + "SessionStore.Get"},
		}},
		// Mount of the request fails, so no rule m applies.
		{rule: "", name: "error in Mount before the action", over: "HTTP", do: mounts("error", overHTTP(action("act"))), want: effects{
			ran:    []string{mountOfPost},
			answer: "500" + noStore + plainText,
			this:   []string{mountFailed},
			log:    []string{"ERROR Mount failed error=photo: Mount failed"},
		}},
		{rule: "", name: "error in Mount before the action", over: "form", do: mounts("error", asForm("act")), want: effects{
			ran:    []string{mountOfPost},
			answer: "500" + plainText,
			this:   []string{mountFailed},
			log:    []string{"ERROR Mount failed error=photo: Mount failed"},
		}},
		{rule: "", name: "panic in Mount before the action", over: "HTTP", do: mounts("panic", overHTTP(action("act"))), want: effects{
			ran:    []string{mountOfPost},
			answer: "500" + noStore + plainText,
			this:   []string{mountFailed},
			log:    []string{logPanic + "Mount"},
		}},
		{rule: "", name: "panic in Mount before the action", over: "form", do: mounts("panic", asForm("act")), want: effects{
			ran:    []string{mountOfPost},
			answer: "500" + plainText,
			this:   []string{mountFailed},
			log:    []string{logPanic + "Mount"},
		}},
		{rule: "", name: "error in Mount before the action", over: onItsSocket, before: showErrors, do: mounts("error", besideSocket(action("act"))), want: effects{
			ran:    []string{mountOfPost},
			page:   firstValues + shownErrors,
			errors: errorList,
			answer: "500" + noStore + plainText,
			this:   []string{mountFailed},
			log:    []string{"ERROR Mount failed error=photo: Mount failed"},
		}},
		{rule: "", name: "panic in Mount before the action", over: onItsSocket, before: showErrors, do: mounts("panic", besideSocket(action("act"))), want: effects{
			ran:    []string{mountOfPost},
			page:   firstValues + shownErrors,
			errors: errorList,
			answer: "500" + noStore + plainText,
			this:   []string{mountFailed},
			log:    []string{logPanic + "Mount"},
		}},
		{rule: "", name: "panic of the store before the action", over: onItsSocket, before: showErrors, do: brokenStore("Get", besideSocket(action("act"))), want: effects{
			page:   firstValues + shownErrors,
			errors: errorList,
			answer: "500" + noStore + plainText,
			this:   []string{panicText},
			log:    []string{logPanic + "SessionStore.Get"},
		}},

		// The guard says no.
		{rule: "m7 r3", name: "guard", over: "socket", before: showErrors, do: refused(errors.New("no right"), onSocket(action("act"))), want: effects{
			ran:    []string{"guard act"},
			page:   generalError("no right"),
			errors: "_general: no right",
			this:   []string{replyWithError("act", "no right")},
		}},
		{rule: "m7 r3", name: "guard", over: "HTTP", do: refused(errors.New("no right"), overHTTP(action("act"))), want: effects{
			ran:    []string{mountOfPost, "guard act"},
			page:   generalError("no right"),
			errors: "_general: no right",
			answer: jsonReply,
			this:   []string{`reply to "act": {_general: no right} full page`},
		}},
		{rule: "m7 r3", name: "guard", over: "form", do: refused(errors.New("no right"), asForm("act")), want: effects{
			ran:    []string{mountOfPost, "guard act"},
			page:   generalError("no right"),
			answer: htmlPage,
			this:   []string{"HTML"},
		}},
		{rule: "m7 r3", name: "guard with ErrNotFound", over: "socket", before: showErrors, do: refused(ErrNotFound, onSocket(action("act"))), want: effects{
			ran:    []string{"guard act"},
			page:   generalError("not found"),
			errors: "_general: not found",
			this:   []string{replyWithError("act", "not found")},
		}},
		{rule: "m7 r3", name: "guard with ErrNotFound", over: "HTTP", do: refused(ErrNotFound, overHTTP(action("act"))), want: effects{
			ran:    []string{mountOfPost, "guard act"},
			answer: "404" + noStore + plainText,
			this:   []string{"404 page not found"},
		}},
		{rule: "m7 r3", name: "guard with ErrNotFound", over: "form", do: refused(ErrNotFound, asForm("act")), want: effects{
			ran:    []string{mountOfPost, "guard act"},
			answer: "404" + plainText,
			this:   []string{"404 page not found"},
		}},
		{rule: "m7 r3", name: "panic of the guard", over: "socket", before: showErrors, do: refused(errGuardPanics, onSocket(action("act"))), want: effects{
			ran:    []string{"guard act"},
			page:   generalError(panicText),
			errors: "_general: " + panicText,
			this:   []string{replyWithError("act", panicText)},
			log:    []string{logPanic + "WithActionGuard"},
		}},
		{rule: "m7 r3", name: "panic of the guard", over: "HTTP", do: refused(errGuardPanics, overHTTP(action("act"))), want: effects{
			ran:    []string{mountOfPost, "guard act"},
			page:   generalError(panicText),
			errors: "_general: " + panicText,
			answer: jsonReply,
			this:   []string{`reply to "act": {_general: ` + panicText + "} full page"},
			log:    []string{logPanic + "WithActionGuard"},
		}},
		{rule: "m7 r3", name: "panic of the guard", over: "form", do: refused(errGuardPanics, asForm("act")), want: effects{
			ran:    []string{mountOfPost, "guard act"},
			page:   generalError(panicText),
			answer: htmlPage,
			this:   []string{"HTML"},
			log:    []string{logPanic + "WithActionGuard"},
		}},
		{rule: "m5 r3", name: "guard for a request with a file", over: "HTTP", do: refused(errors.New("no right"), withFile("application/json")), want: effects{
			ran:    []string{mountOfPost, "guard upload"},
			answer: "403" + noStore + plainText,
			this:   []string{"Forbidden"},
		}},
		{rule: "m5 r3", name: "guard for a request with a file", over: "form", do: refused(errors.New("no right"), withFile("text/html")), want: effects{
			ran:    []string{mountOfPost, "guard upload"},
			answer: "403" + plainText,
			this:   []string{"Forbidden"},
		}},
		{rule: "m5 r3", name: "guard with ErrNotFound for a request with a file", over: "HTTP", do: refused(ErrNotFound, withFile("application/json")), want: effects{
			ran:    []string{mountOfPost, "guard upload"},
			answer: "404" + noStore + plainText,
			this:   []string{"404 page not found"},
		}},
		{rule: "m5 r3", name: "panic of the guard for a request with a file", over: "HTTP", do: refused(errGuardPanics, withFile("application/json")), want: effects{
			ran:    []string{mountOfPost, "guard upload"},
			answer: "403" + noStore + plainText,
			this:   []string{"Forbidden"},
			log:    []string{logPanic + "WithActionGuard"},
		}},
		{rule: "m5 r3", name: "panic of the guard for a request with a file", over: "form", do: refused(errGuardPanics, withFile("text/html")), want: effects{
			ran:    []string{mountOfPost, "guard upload"},
			answer: "403" + plainText,
			this:   []string{"Forbidden"},
			log:    []string{logPanic + "WithActionGuard"},
		}},

		// The method opens a different page.
		{rule: "m7 r4", name: "redirect", over: "socket", before: showErrors, do: onSocket(action("leave")), want: effects{
			ran:   []string{"guard leave"},
			page:  "count=1 stored=1 synced=1 text=left loading=false",
			this:  []string{"opens /next (n=7) done"},
			other: []string{"push: synced=1", "push: text=heard"},
			saved: []string{"stored=1 synced=1"},
		}},
		{rule: "m7 r4", name: "redirect", over: "HTTP", do: overHTTP(action("leave")), want: effects{
			ran:    []string{mountOfPost, "guard leave"},
			answer: "303" + noStore + nextPage,
			other:  []string{"push: synced=1", "push: text=heard"},
			saved:  []string{"stored=1 synced=1"},
		}},
		{rule: "m7 r4", name: "redirect", over: "form", do: asForm("leave"), want: effects{
			ran:    []string{mountOfPost, "guard leave"},
			answer: "303" + nextPage,
			other:  []string{"push: synced=1", "push: text=heard"},
			saved:  []string{"stored=1 synced=1"},
		}},
		{rule: "m7 r4", name: "error after a redirect", over: "HTTP", do: overHTTP(action("leaveAndFail")), want: effects{
			ran:    []string{mountOfPost, "guard leaveAndFail"},
			answer: "303" + noStore + nextPage,
		}},
		{rule: "m7 r4", name: "error after a redirect", over: "form", do: asForm("leaveAndFail"), want: effects{
			ran:    []string{mountOfPost, "guard leaveAndFail"},
			answer: "303" + nextPage,
		}},
		{rule: "m7 r4", name: "panic after a redirect", over: "HTTP", do: overHTTP(action("leaveAndPanic")), want: effects{
			ran:    []string{mountOfPost, "guard leaveAndPanic"},
			answer: "303" + noStore + nextPage,
			log:    []string{logPanic + "leaveAndPanic"},
		}},
		{rule: "m7 r4", name: "panic after a redirect", over: "form", do: asForm("leaveAndPanic"), want: effects{
			ran:    []string{mountOfPost, "guard leaveAndPanic"},
			answer: "303" + nextPage,
			log:    []string{logPanic + "leaveAndPanic"},
		}},

		// The template cannot show the new data. The data stays, and the full page
		// that the test asks for has the same error.
		{rule: "m7 r6", name: "error in the template", over: "socket", before: showErrors, do: onSocket(action("spoilPage")), want: effects{
			ran:    []string{"guard spoilPage"},
			page:   "count=1 stored=1 synced=1 text=bad loading=false",
			errors: "_general: " + pageErrorText,
			this:   []string{`reply to "spoilPage" (n=7): {_general: ` + pageErrorText + "}"},
			other:  []string{"push: synced=1"},
			saved:  []string{"stored=1 synced=1"},
			log:    []string{"ERROR Template update execution failed " + templateError},
		}},
		{rule: "m7 r6", name: "error in the template", over: "HTTP", do: overHTTP(action("spoilPage")), want: effects{
			ran:    []string{mountOfPost, "guard spoilPage"},
			answer: "500" + noStore + plainText,
			this:   []string{pageErrorText},
			other:  []string{"push: synced=1"},
			saved:  []string{"stored=1 synced=1"},
			log:    []string{"ERROR Template execution failed " + templateError},
		}},
		{rule: "m7 r6", name: "error in the template", over: "form", do: asForm("spoilPage"), want: effects{
			ran:    []string{mountOfPost, "guard spoilPage"},
			answer: backToPage,
			other:  []string{"push: synced=1"},
			saved:  []string{"stored=1 synced=1"},
		}},
		{rule: "m7 r5", name: "error in the action and in the template", over: "form", do: mounts("spoil", asForm("break")), want: effects{
			ran:    []string{mountOfPost, "guard break", "Break", "form schema"},
			answer: "500" + plainText,
			this:   []string{pageErrorText},
			log:    []string{"ERROR Template execution failed " + templateError},
		}},

		// The server refuses the start of an upload. The page shows the reason at the
		// field. Over HTTP only the event of the client has it.
		{rule: "m5 r3", name: "guard at the start of an upload of two files", over: "socket", before: showErrors, do: refused(errors.New("no right"), onSocket(startTwoUploads)), want: effects{
			ran:    []string{"guard upload_start"},
			page:   firstValues + shownErrors + " upload=no right",
			errors: errorList,
			this:   []string{refusal("photo", "no right"), "push: upload=no right"},
			log:    []string{logUploadStart + "no right"},
		}},
		{rule: "m5 r3", name: "guard at the start of an upload of two files", over: "HTTP", do: refused(errors.New("no right"), startOverHTTP(startTwoUploads)), want: effects{
			ran:    []string{mountOfPost, "guard upload_start"},
			answer: jsonReply,
			this:   []string{refusal("photo", "no right")},
		}},
		{rule: "m5 r3", name: "guard that hides the page at the start of an upload", over: "HTTP", do: refused(ErrNotFound, startOverHTTP(startTwoUploads)), want: effects{
			ran:    []string{mountOfPost, "guard upload_start"},
			answer: jsonReply,
			this:   []string{refusal("photo", ErrNotFound.Error())},
		}},
		{rule: "m5", name: "start of an upload that the app did not declare", over: "socket", before: showErrors, do: onSocket(fmt.Sprintf(startUpload, "nosuch")), want: effects{
			ran:    []string{"guard upload_start"},
			page:   firstValues + shownErrors,
			errors: errorList,
			this:   []string{refusal("nosuch", undeclared)},
			log:    []string{logUploadStart + undeclared},
		}},
		{rule: "m5", name: "start of an upload that the app did not declare", over: "HTTP", do: startOverHTTP(fmt.Sprintf(startUpload, "nosuch")), want: effects{
			ran:    []string{mountOfPost, "guard upload_start"},
			answer: jsonReply,
			this:   []string{refusal("nosuch", undeclared)},
		}},
		{rule: "m5", name: "start of an upload without an address", over: "socket", opts: withoutAddress(errors.New("secret")), before: showErrors, do: onSocket(fmt.Sprintf(startUpload, "photo")), want: effects{
			ran:    []string{"guard upload_start"},
			page:   firstValues + shownErrors + " upload=" + noUploadNow,
			errors: errorList,
			this:   []string{refusal("photo", noUploadNow), "push: upload=" + noUploadNow},
			log:    []string{logNoAddress + "secret"},
		}},
		{rule: "m5", name: "start of an upload without an address", over: "HTTP", opts: withoutAddress(errors.New("secret")), do: startOverHTTP(fmt.Sprintf(startUpload, "photo")), want: effects{
			ran:    []string{mountOfPost, "guard upload_start"},
			answer: jsonReply,
			this:   []string{refusal("photo", noUploadNow)},
			log:    []string{logNoAddress + "secret"},
		}},
		{rule: "m5", name: "start of an upload with a FieldError for the user", over: "HTTP", opts: withoutAddress(NewFieldError("photo", errors.New("only for members"))), do: startOverHTTP(fmt.Sprintf(startUpload, "photo")), want: effects{
			ran:    []string{mountOfPost, "guard upload_start"},
			answer: jsonReply,
			this:   []string{refusal("photo", "only for members")},
		}},
		{rule: "m7 r2", name: "form with a refused file", over: "HTTP", opts: onlyPDF, do: withFile("application/json"), want: effects{
			ran:    []string{mountOfPost, "guard upload", mountOfPost},
			page:   firstValues,
			errors: wrongFormFile,
			answer: jsonReply,
			this:   []string{`reply to "submit": {` + wrongFormFile + "} full page"},
			other:  []string{"upload_progress"},
		}},
		{rule: "m7 r2", name: "form with a refused file", over: "form", opts: onlyPDF, do: withFile("text/html"), want: effects{
			ran:    []string{mountOfPost, "guard upload", mountOfPost},
			page:   firstValues,
			answer: htmlPage,
			this:   []string{"HTML"},
			other:  []string{"upload_progress"},
		}},
		{rule: "m3", name: "form that did not arrive whole", over: "HTTP", opts: streamed, do: withHalfAFile("application/json"), want: effects{
			ran:    []string{mountOfPost, "guard upload", "OnUpload"},
			answer: "400" + noStore + plainText,
			this:   []string{`failed to read form value "lvt-action": unexpected EOF`},
			other:  []string{"upload_progress"},
			log:    []string{logOnUploadAsync, logOnUploadPublish, logOnUploadStream},
		}},
		{rule: "m3", name: "form that did not arrive whole", over: "form", do: withHalfAFile("text/html"), want: effects{
			ran:    []string{mountOfPost, "guard upload"},
			answer: "400" + plainText,
			this:   []string{"failed to parse form: unexpected EOF"},
			other:  []string{"upload_progress"},
		}},
		{rule: "m7 r2", name: "file whose OnUpload asks for work", over: "HTTP", opts: streamed, do: withFile("application/json"), want: effects{
			ran:    []string{mountOfPost, "guard upload", "OnUpload", mountOfPost},
			page:   firstValues,
			answer: jsonReply,
			this:   []string{`reply to "submit": full page`},
			other:  []string{"upload_progress"},
			log:    []string{logOnUploadAsync, logOnUploadPublish, logOnUploadStream},
		}},

		// The end of an upload. The error of the form stays.
		{rule: "m5 r6", name: "end of an upload", over: "socket", before: startSocketUpload("photo"), do: endSocketUpload, want: effects{
			ran:    []string{"guard upload_photo_complete", "UploadPhotoComplete"},
			page:   "count=1 stored=1 synced=1 text=1 photo async event loading=false name=too short",
			errors: "name: too short",
			this: []string{
				`reply to "upload_photo_complete" (n=7): count=1 stored=1 synced=1 text=1 photo loading=true photo=`,
				"push (n=7): text=1 photo async loading=false",
				"push (n=7): text=1 photo async event",
			},
			other: []string{"push: synced=1", "push: text=heard"},
			saved: []string{"stored=1 synced=1"},
		}},
		{rule: "m5 r6", name: "end of an upload", over: "HTTP", before: startHTTPUpload("photo"), do: endHTTPUpload, want: effects{
			ran:    []string{mountOfPost, "guard upload_photo_complete", "UploadPhotoComplete"},
			page:   "count=1 stored=1 synced=1 text=1 photo async loading=false",
			answer: jsonReply,
			this:   []string{`reply to "upload_photo_complete": full page`},
			other:  []string{"push: synced=1", "push: text=heard"},
			saved:  []string{"stored=1 synced=1"},
			log:    []string{logStreamInPost + "upload_photo_complete"},
		}},
		{rule: "m5 r2", name: "end of an upload without a method", over: "socket", before: startSocketUpload("silent"), do: endSocketUpload, want: effects{
			page:   firstValues + " name=too short",
			errors: "name: too short",
			this:   []string{`reply to "upload_silent_complete" (n=7): photo=`},
		}},
		{rule: "m5 r2", name: "end of an upload without a method", over: "HTTP", before: startHTTPUpload("silent"), do: endHTTPUpload, want: effects{
			ran:    []string{mountOfPost},
			page:   firstValues,
			answer: jsonReply,
			this:   []string{`reply to "upload_silent_complete": full page`},
		}},
		{rule: "m5 r5", name: "end of an upload with an error", over: "socket", before: startSocketUpload("broken"), do: endSocketUpload, want: effects{
			ran:    []string{"guard upload_broken_complete", "Break"},
			page:   firstValues + " name=too short photo=no photo flash=try again",
			errors: "name: too short, photo: no photo",
			this:   []string{`reply to "upload_broken_complete" (n=7): {photo: no photo} photo=no photo flash=try again`},
			log:    []string{"WARN Upload action failed action=upload_broken_complete error=photo: no photo"},
		}},
		{rule: "m5 r5", name: "end of an upload with an error", over: "HTTP", before: startHTTPUpload("broken"), do: endHTTPUpload, want: effects{
			ran:    []string{mountOfPost, "guard upload_broken_complete", "Break"},
			page:   firstValues + " photo=no photo flash=try again",
			errors: "photo: no photo",
			answer: jsonReply,
			this:   []string{`reply to "upload_broken_complete": {photo: no photo} full page`},
			log:    []string{"WARN Upload action failed action=upload_broken_complete error=photo: no photo"},
		}},

		// A push. The errors of the page stay, because a different tab does not correct
		// the text of this user.
		{rule: "r6", name: "push by Publish", over: "socket", before: showErrors, do: published("act"), want: effects{
			ran:    []string{"Act", "form schema"},
			page:   "count=1 stored=1 synced=1 text=acted event loading=false" + shownErrors,
			errors: errorList,
			this:   []string{"push: count=1 stored=1 synced=1 text=acted", "push: text=acted event"},
			saved:  []string{"stored=1 synced=1"},
			log:    []string{logPublishInPush + "act", logAsyncInPush + "act"},
		}},
		{rule: "r6", name: "push by TriggerAction", over: "socket", before: showErrors, do: func(b *causeBrowser) {
			if err := b.app.session.TriggerAction("act", nil); err != nil {
				b.Error(err)
			}
		}, want: effects{
			ran:    []string{"Act", "form schema"},
			page:   "count=1 stored=1 synced=1 text=acted event loading=false" + shownErrors,
			errors: errorList,
			this:   []string{"push: count=1 stored=1 synced=1 text=acted", "push: text=acted event"},
			other:  []string{"push: count=1 stored=1 synced=1 text=acted", "push: text=acted event"},
			saved:  []string{"stored=1 synced=1", "stored=1 synced=1"},
			log:    []string{logPublishInPush + "act", logPublishInPush + "act", logAsyncInPush + "act", logAsyncInPush + "act"},
		}},
		{rule: "r2", name: "push without a method", over: "socket", before: showErrors, do: published("nosuch"), want: effects{
			page:   firstValues + shownErrors,
			errors: errorList,
		}},
		{rule: "r5", name: "push with an error", over: "socket", before: showErrors, do: published("break"), want: effects{
			ran:    []string{"Break", "form schema"},
			page:   firstValues + shownErrors + " flash=try again",
			errors: errorList,
			log:    []string{"WARN Dispatched action failed action=break error=photo: no photo"},
		}},
		{rule: "r5", name: "push with a panic", over: "socket", before: showErrors, do: published("boom"), want: effects{
			ran:    []string{"Boom"},
			page:   firstValues + shownErrors,
			errors: errorList,
			this:   nil,
			log:    []string{logPanic + "boom"},
		}},
		{rule: "r6", name: "push with an error in the template", over: "socket", before: showErrors, do: published("spoilPage"), want: effects{
			page:   "count=1 stored=1 synced=1 text=bad loading=false",
			errors: "_general: " + pageErrorText,
			this:   []string{brokenPage},
			saved:  []string{"stored=1 synced=1"},
			log:    []string{"WARN sendUpdate failed during dispatched action action=spoilPage " + templateError},
		}},

		// The result of an Async or an event of a stream.
		{rule: "r6", name: "Async result", over: "socket", before: loading("async", ""), do: nothingMore, want: effects{
			page:   "count=1 stored=1 synced=1 text=result loading=false" + shownErrors,
			errors: errorList,
			this:   []string{"push (n=5): count=1 stored=1 synced=1 text=result loading=false"},
			other:  []string{"push: synced=1"},
			saved:  []string{"stored=1 synced=1"},
			log:    []string{logResultAsync, logResultPublish},
		}},
		{rule: "r5", name: "Async result with an error", over: "socket", before: loading("async", "error"), do: nothingMore, want: effects{
			page:   firstValues + shownErrors + " general=no result",
			errors: "_general: no result, " + errorList,
			this:   []string{"push (n=5): loading=false general=no result"},
			log:    []string{"WARN Async apply failed error=no result"},
		}},
		{rule: "r5", name: "Async result with a panic", over: "socket", before: loading("async", "panic"), do: nothingMore, want: effects{
			page:   firstValues + shownErrors + " general=" + panicText,
			errors: "_general: " + panicText + ", " + errorList,
			this:   []string{"push (n=5): loading=false general=" + panicText},
			log:    []string{logPanic + "Async"},
		}},
		// The page shows the error that the method gets.
		{rule: "r6", name: "Async work with http.ErrAbortHandler", over: "socket", before: load("abort", ""), do: nothingMore, want: effects{
			page: "count=0 stored=0 synced=0 text=" + panicText + " loading=false",
			this: []string{"push (n=5): text=" + panicText + " loading=false"},
			log:  []string{logPanic + "Async"},
		}},
		{rule: "r6", name: "Async result with an error in the template", over: "socket", before: loading("async", "spoil"), do: nothingMore, want: effects{
			page:   "count=1 stored=1 synced=1 text=bad loading=false",
			errors: "_general: " + pageErrorText,
			this:   []string{brokenPage + " (n=5)", "push: loading=false general=" + pageErrorText},
			other:  []string{"push: synced=1"},
			saved:  []string{"stored=1 synced=1"},
			log:    []string{"WARN sendUpdate failed during Async completion " + templateError},
		}},
		{rule: "r6", name: "event of a stream", over: "socket", before: loading("stream", ""), do: nothingMore, want: effects{
			page:   "count=1 stored=1 synced=1 text=result loading=false" + shownErrors,
			errors: errorList,
			this:   []string{"push (n=5): count=1 stored=1 synced=1 text=result"},
			other:  []string{"push: synced=1"},
			saved:  []string{"stored=1 synced=1"},
			log:    []string{logResultAsync, logResultPublish},
		}},
		{rule: "r5", name: "event of a stream with an error", over: "socket", before: loading("stream", "error"), do: nothingMore, want: effects{
			page:   firstValues + shownErrors,
			errors: errorList,
			log:    []string{`WARN Stream apply failed error=stream "events": no result`},
		}},
		{rule: "r6", name: "event of a stream with an error in the template", over: "socket", before: loading("stream", "spoil"), do: nothingMore, want: effects{
			page:   "count=1 stored=1 synced=1 text=bad loading=false",
			errors: "_general: " + pageErrorText,
			this:   []string{brokenPage + " (n=5)"},
			other:  []string{"push: synced=1"},
			saved:  []string{"stored=1 synced=1"},
			log:    []string{"WARN sendUpdate failed during Stream completion " + templateError},
		}},

		// Causes that run Mount and no method. Only the link clears the errors of the
		// page.
		{rule: "m6 r6", name: "link", over: "socket", before: showErrors, do: mounts("everything", onSocket(action(actionNavigate))), want: effects{
			ran:   []string{"Mount reconnect", "form schema"},
			page:  "count=1 stored=1 synced=1 text=mounted async event loading=false",
			this:  []string{`reply to "__navigate__" (n=7): count=1 stored=1 synced=1 text=mounted loading=true name= photo=`, "push (n=7): text=mounted async loading=false", "push: text=mounted async event"},
			other: []string{"push: synced=1", "push: text=heard"},
			saved: []string{"stored=1 synced=1"},
		}},
		{rule: "m6 r5", name: "link with an error in Mount", over: "socket", before: showErrors, do: mounts("error", onSocket(action(actionNavigate))), want: effects{
			ran:    []string{"Mount reconnect"},
			page:   firstValues + " photo=Mount failed",
			errors: "photo: Mount failed",
			this:   []string{`reply to "__navigate__" (n=7): {photo: Mount failed} name= photo=Mount failed`},
		}},
		{rule: "m6", name: "link", over: "HTTP", do: overHTTP(action(actionNavigate)), want: effects{
			answer: "400" + noStore + plainText,
			this:   []string{"action __navigate__ is only supported over WebSocket"},
		}},
		{rule: "r6", name: "remount", over: "socket", before: showErrors, do: mounts("everything", remount), want: effects{
			ran:    []string{"Mount reconnect", "form schema"},
			page:   "count=1 stored=1 synced=1 text=mounted async event loading=false" + shownErrors,
			errors: errorList,
			this:   []string{"push: count=1 stored=1 synced=1 text=mounted", "push: text=mounted async", "push: text=mounted async event"},
			saved:  []string{"stored=1 synced=1"},
			log:    []string{logPublishInPush + "__remount__"},
		}},
		{rule: "r5", name: "remount with an error in Mount", over: "socket", before: showErrors, do: mounts("error", remount), want: effects{
			ran:    []string{"Mount reconnect"},
			page:   firstValues + shownErrors,
			errors: errorList,
			log:    []string{"WARN Dispatched action failed action=__remount__ error=photo: Mount failed"},
		}},
		{rule: "r5", name: "tab sync with a panic of the store", over: "socket", before: showErrors, do: brokenStore("Get after Set", func(b *causeBrowser) { b.send("other", action("sync")) }), want: effects{
			page:   firstValues + shownErrors,
			errors: errorList,
			other:  []string{`reply to "sync" (n=7): synced=1`},
			saved:  []string{"stored=0 synced=1"},
			log:    []string{logPanic + "SessionStore.Get"},
		}},
		{rule: "r6", name: "tab sync", over: "socket", before: showErrors, do: mounts("everything", func(b *causeBrowser) { b.send("other", action("sync")) }), want: effects{
			ran:    []string{"Mount reconnect", "form schema"},
			page:   "count=1 stored=1 synced=2 text=mounted async event loading=false" + shownErrors,
			errors: errorList,
			this:   []string{"push: count=1 stored=1 synced=2 text=mounted", "push: text=mounted async", "push: text=mounted async event"},
			other:  []string{`reply to "sync" (n=7): synced=1`},
			saved:  []string{"stored=0 synced=1", "stored=1 synced=2"},
			log:    []string{logPublishInPush + "__sync__"},
		}},

		{rule: "m4", name: "full page", over: "socket", before: showErrors, do: onSocket(action(actionFull)), want: effects{
			page:   firstValues + shownErrors,
			errors: errorList,
			this:   []string{`reply to "__full__": {` + errorList + "} full page"},
		}},
		{rule: "m4", name: "full page", over: "HTTP", do: overHTTP(action(actionFull)), want: effects{
			answer: "400" + noStore + plainText,
			this:   []string{"action __full__ is only supported over WebSocket"},
		}},
		// It is the first tree of a page without a WebSocket, and no message.
		{rule: "", name: "GET for JSON", over: "HTTP", do: func(b *causeBrowser) {
			b.keep(b.request(http.MethodGet, "", "Accept", "application/json"))
		}, want: effects{
			ran:    []string{"Mount initial_mount"},
			page:   firstValues,
			answer: jsonReply,
			this:   []string{`reply to "": full page`},
			saved:  []string{"stored=0 synced=0"},
		}},

		{rule: "m1", name: "ping", over: "socket", before: showErrors, do: onSocket(ping()), want: effects{
			page:   firstValues + shownErrors,
			errors: errorList,
			this:   []string{"pong after 0s"},
		}},
		{rule: "m1", name: "ping", over: "HTTP", do: overHTTP(ping()), want: effects{
			answer: "400" + noStore + plainText,
			this:   []string{"action __ping__ is only supported over WebSocket"},
		}},
		{rule: "m1", name: "ping during a slow action", over: "socket", do: func(b *causeBrowser) {
			b.send("this", action("slow"))
			synctest.Wait()
			b.send("this", ping())
		}, want: effects{
			ran:  []string{"guard slow"},
			page: firstValues,
			this: []string{`reply to "slow" (n=7):`, "pong after 0s"},
		}},
		// One click waits in the channel and one in the reader, so the ping stays in the
		// network. The reader then sends a pong each second.
		{rule: "m1", name: "ping during a slow action and two clicks", over: "socket", do: func(b *causeBrowser) {
			for _, message := range []string{action("slow"), action("submit"), action("submit"), ping()} {
				b.send("this", message)
				synctest.Wait()
			}
		}, want: effects{
			ran:  []string{"guard slow"},
			page: firstValues,
			this: []string{
				`reply to "slow" (n=7):`, `reply to "submit" (n=7):`, `reply to "submit" (n=7):`,
				"pong after 1s", "pong after 2s", "pong after 3s", "pong after 3.5s",
			},
		}},

		// Each page can send one message in a second.
		{rule: "m2", name: "rate limit", over: "socket", opts: oneMessage, before: showNameError, do: onSocket(action("act")), want: effects{
			page:   firstValues + " name=too short",
			errors: "name: too short",
			this:   []string{`reply to "" (n=7): ` + tooMany},
		}},
		{rule: "m7 r6", name: "rate limit", over: "HTTP", opts: oneMessage, before: overHTTP(action("showNameError")), do: overHTTP(action("sync")), want: effects{
			ran:    []string{mountOfPost, "guard sync"},
			page:   "count=0 stored=0 synced=1 loading=false",
			answer: jsonReply,
			this:   []string{`reply to "sync": full page`},
			other:  []string{"push: synced=1"},
			saved:  []string{"stored=0 synced=1"},
		}},
		{rule: "m2", name: "rate limit for the full page", over: "socket", opts: oneMessage, before: showNameError, do: onSocket(action(actionFull)), want: effects{
			page:   firstValues + " name=too short",
			errors: "name: too short",
			this:   []string{`reply to "__full__" (n=7): ` + tooMany},
		}},
		{rule: "m1", name: "rate limit for a ping", over: "socket", opts: oneMessage, before: showNameError, do: onSocket(ping()), want: effects{
			page:   firstValues + " name=too short",
			errors: "name: too short",
			this:   []string{"pong after 0s"},
		}},
		{rule: "m2", name: "rate limit for a ping of more than 256 bytes", over: "socket", opts: oneMessage, before: showNameError, do: onSocket(ping() + strings.Repeat(" ", 256)), want: effects{
			page:   firstValues + " name=too short",
			errors: "name: too short",
			this:   []string{`reply to "": ` + tooMany},
		}},
		{rule: "m2", name: "rate limit for a message that cannot be read", over: "socket", opts: oneMessage, before: showNameError, do: onSocket("nonsense"), want: effects{
			page:   firstValues + " name=too short",
			errors: "name: too short",
			this:   []string{`reply to "": ` + tooMany},
		}},

		{rule: "m3", name: "message that cannot be read", over: "socket", before: showErrors, do: onSocket("nonsense"), want: effects{
			page:   firstValues + shownErrors,
			errors: errorList,
			log:    []string{"WARN Failed to parse message error=" + unreadable},
		}},
		{rule: "m3", name: "message that cannot be read", over: "HTTP", do: overHTTP("nonsense"), want: effects{
			answer: "400" + noStore + plainText,
			this:   []string{unreadable},
		}},
	}

	// A file of a wrong type.
	for _, mode := range []UploadMode{UploadModeVolume, UploadModeDirect, UploadModeProxied, UploadModePreview} {
		config := UploadConfig{Mode: mode, Accept: []string{".pdf"}}
		if mode == UploadModeDirect {
			config.External = uniqueAddress{}
		}
		opts := []Option{WithUpload("photo", config)}
		name := fmt.Sprintf("refused file in the mode %s", mode)
		table = append(table, cause{rule: "m5", name: name, over: "socket", opts: opts, before: showErrors, do: onSocket(fmt.Sprintf(startUpload, "photo")), want: effects{
			ran:    []string{"guard upload_start"},
			page:   firstValues + shownErrors + " upload=" + wrongType,
			errors: errorList,
			this:   []string{refusal("photo", wrongType), "push: upload=" + wrongType},
		}}, cause{rule: "m5", name: name, over: "HTTP", opts: opts, do: startOverHTTP(fmt.Sprintf(startUpload, "photo")), want: effects{
			ran:    []string{mountOfPost, "guard upload_start"},
			answer: jsonReply,
			this:   []string{refusal("photo", wrongType)},
		}})
	}
	return table
}
