package livetemplate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"maps"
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
)

// phaseB chooses the lines of the table that Phase B of the plan M5b changes.
// Phase B sets it to true, and then puts the new line in place of each
// changesInPhaseB.
const phaseB = false

// changesInPhaseB is a line of the table that Phase B changes. "" is no line.
func changesInPhaseB(today, plan string) string {
	if today == plan {
		panic("this line does not change: " + today)
	}
	if phaseB {
		return plan
	}
	return today
}

// The plan gives only the first two of these. Phase B chooses the others, and
// then changes them here.
const (
	unknownActionText = "This action does not exist."
	brokenPage        = "error render"
	panicText         = "An error occurred. Please try again."
	pushPanic         = "error panic"
	logUnknownAction  = "WARN No method has the name of the action"
	logPanic          = "ERROR The method panicked"
	logResultPublish  = "WARN Publish calls inside the result of an Async or a Stream are ignored"
	logResultAsync    = "WARN Async() calls inside the result of an Async or a Stream are ignored"
)

// effects is all that one cause does.
type effects struct {
	ran    []string // the guard and the methods, for this page only
	page   string   // the data of this page afterwards, without empty fields
	errors string   // its field errors afterwards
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
	`{{if .Bad}}{{index .Text 99}}{{end}}<form><input name="title" required></form>`

// causeApp is the controller, the guard, the SessionStore and the log of one
// case. It keeps what they see.
type causeApp struct {
	mu      sync.Mutex
	ran     []string
	saved   []string
	logged  []string
	stored  map[string]any
	refuse  error  // the answer of the guard
	mount   string // what the next Mount of this page does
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
	if pageName(ctx) == "this" {
		a.add(&a.ran, what)
	}
}

func (a *causeApp) Guard(ctx *Context) error {
	a.runs(ctx, "guard "+ctx.Action())
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.refuse
}

func (a *causeApp) Identify(*http.Request) (string, error) { return "", nil }

func (a *causeApp) GetSessionGroup(*http.Request, string) (string, error) { return "browser", nil }

func (a *causeApp) Get(_ context.Context, group string) any {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stored[group]
}

func (a *causeApp) Set(_ context.Context, group string, value any) error {
	if group == "browser" {
		var s causeState
		if err := json.Unmarshal(value.([]byte), &s); err != nil {
			return err
		}
		a.add(&a.saved, fmt.Sprintf("stored=%d synced=%d", s.Stored, s.Synced))
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.stored[group] = value
	return nil
}

func (a *causeApp) Delete(context.Context, string) {}

func (a *causeApp) List(context.Context) []string { return nil }

func (a *causeApp) Enabled(_ context.Context, level slog.Level) bool { return level >= slog.LevelWarn }

func (a *causeApp) Handle(_ context.Context, r slog.Record) error {
	// The clock of a synctest bubble starts in the year 2000. A goroutine that an
	// earlier test left behind has the real time.
	if r.Time.Year() != 2000 {
		return nil
	}
	line := r.Level.String() + " " + r.Message
	r.Attrs(func(attr slog.Attr) bool {
		if attr.Key == "error" || attr.Key == "action" || attr.Key == "via" {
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
	case "everything":
		return a.everything(s, ctx, "mounted")
	case "error":
		s.Count = 99
		return s, NewFieldError("photo", errors.New("Mount failed"))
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
	s, _ = a.everything(s, ctx, "broken")
	return s, NewFieldError("photo", errors.New("no photo"))
}

func (a *causeApp) Boom(s causeState, ctx *Context) (causeState, error) {
	a.runs(ctx, "Boom")
	panic("boom")
}

func (a *causeApp) Slow(s causeState, _ *Context) (causeState, error) {
	time.Sleep(3 * time.Second)
	return s, nil
}

// Tell sends an action to all pages of the browser, also to its own.
func (a *causeApp) Tell(s causeState, ctx *Context) (causeState, error) {
	s.Count++
	return s, ctx.Session().TriggerAction("heard", nil)
}

func (a *causeApp) Leave(s causeState, ctx *Context) (causeState, error) {
	return s, ctx.Redirect("/next", http.StatusSeeOther)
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
	if ctx.GetString("from") == "stream" {
		Stream(ctx, "events", events, result)
	} else {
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
	s.got = append(s.got, message)
}

// take gives the messages since the last call.
func (s *causeSocket) take() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	got := s.got
	s.got = nil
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
	answers []string // of HTTP
	end     string   // the message that ends the upload of the page
}

// send gives a message to the socket of a page, and does not wait.
func (b *causeBrowser) send(page, message string) { b.sockets[page].in <- message }

// open connects the socket of a page.
func (b *causeBrowser) open(page string) {
	b.sockets[page] = &causeSocket{in: make(chan string, 8), closed: make(chan struct{})}
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header = http.Header{"X-Page": {page}, "Connection": {"Upgrade"}, "Upgrade": {"websocket"}, "Sec-Websocket-Version": {"13"}, "Sec-Websocket-Key": {"dGhlIHNhbXBsZSBub25jZQ=="}}
	go b.serve(httptest.NewRecorder(), r)
	synctest.Wait()
}

// serve is net/http, which writes a panic to the log.
func (b *causeBrowser) serve(w http.ResponseWriter, r *http.Request) {
	defer func() {
		if p := recover(); p != nil {
			b.app.add(&b.app.logged, fmt.Sprint("net/http: panic serving: ", p))
		}
	}()
	b.handler.ServeHTTP(w, r)
}

// request sends a request over HTTP. header has pairs of a name and a value.
func (b *causeBrowser) request(method, body string, header ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "/", strings.NewReader(body))
	r.Header.Set("X-Page", "this")
	for pair := range slices.Chunk(header, 2) {
		r.Header.Set(pair[0], pair[1])
	}
	w := httptest.NewRecorder()
	w.Code = 0
	b.serve(w, r)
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
	if strings.HasPrefix(w.Body.String(), "{") {
		b.answers = append(b.answers, w.Body.String())
	} else {
		b.answers = append(b.answers, answerLine(w))
	}
}

// postForm sends a form as a browser without JavaScript does.
func (b *causeBrowser) postForm(form url.Values) {
	b.keep(b.request(http.MethodPost, form.Encode(), "Content-Type", "application/x-www-form-urlencoded", "Accept", "text/html"))
}

func answerLine(w *httptest.ResponseRecorder) string {
	if address := w.Header().Get("Location"); address != "" {
		return fmt.Sprint(w.Code, " ", address)
	}
	if w.Code == 0 {
		return "no answer"
	}
	return fmt.Sprint(w.Code, " ", strings.TrimSpace(w.Body.String()))
}

func ping() string {
	return fmt.Sprintf(`{"action":%q,"data":{"wire":%d}}`, actionPing, send.Wire)
}

func action(name string) string { return fmt.Sprintf(`{"action":%q,"n":7}`, name) }

const startUpload = `{"action":"upload_start","upload_name":%q,"files":[{"name":"cat.png","type":"image/png","size":5}]}`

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
		b.end = fmt.Sprintf(`{"action":"upload_complete","upload_name":%q,"entries":[{"client_name":"cat.png","type":"image/png","size":5,"ref":%q}]}`, field, file.External.URL)
	}
}

func endSocketUpload(b *causeBrowser) { b.send("this", b.end) }

func endHTTPUpload(b *causeBrowser) { b.postJSON(b.end, uploadPhaseHeader, "complete") }

type causeFile struct {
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
	Tree    map[string]any
	Answers int
	Meta    *struct {
		Success bool
		Action  string
		Errors  map[string]string
	}
	Pong       bool
	Type, Code string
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
			return message[:4] + "HTML"
		}
		return message
	}
	switch {
	case m.Pong:
		return "pong"
	case m.UploadName != "" && len(m.Entries) == 1:
		if m.Entries[0].Error != "" {
			return fmt.Sprintf("upload %s: %s is refused: %s", m.UploadName, m.Entries[0].ClientName, m.Entries[0].Error)
		}
		return fmt.Sprintf("upload %s: %s", m.UploadName, m.Entries[0].ClientName)
	case m.Tree == nil:
		return strings.TrimSpace(m.Type + " " + m.Code + number(m.Answers))
	}
	line := "push" + number(m.Answers) + ":"
	if m.Meta != nil {
		line = fmt.Sprintf("reply to %q%s:", m.Meta.Action, number(m.Answers))
		if m.Meta.Success != (len(m.Meta.Errors) == 0) {
			line += fmt.Sprintf(" success=%t", m.Meta.Success)
		}
		if len(m.Meta.Errors) > 0 {
			line += " {" + listErrors(m.Meta.Errors) + "}"
		}
	}
	if m.Tree["s"] != nil {
		return line + " full page"
	}
	return strings.TrimSpace(line + " " + strings.Join(m.values(), " "))
}

func number(n int) string {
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
	name   string
	over   string // "socket", "HTTP", "form" without JavaScript, or "HTTP beside a socket"
	opts   []Option
	before func(*causeBrowser) // the page before the cause
	do     func(*causeBrowser)
	want   effects
}

// observe runs the cause in a new app and returns what it does.
func (c cause) observe(t *testing.T) (got effects) {
	app := &causeApp{stored: map[string]any{}}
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
	if hasSocket {
		b.open("this")
	}
	if c.before != nil {
		c.before(b)
		synctest.Wait()
	}
	for _, s := range b.sockets {
		s.take()
	}
	b.answers = nil
	app.forget()

	c.do(b)
	time.Sleep(10 * time.Second) // of the bubble: the Async, the Stream and the slow action end
	synctest.Wait()
	app.mu.Lock()
	got.ran, got.saved, got.log = app.ran, app.saved, slices.Sorted(slices.Values(app.logged))
	app.mu.Unlock()
	got.other = describeAll(b.sockets["other"].take())
	got.this = describeAll(b.answers)
	page := strings.Join(b.answers, "")
	if hasSocket {
		got.this = append(got.this, describeAll(b.sockets["this"].take())...)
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
		t.Run(strings.ReplaceAll(c.name+" over "+c.over, " ", "_"), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				got := reflect.ValueOf(c.observe(t))
				want := reflect.ValueOf(c.want)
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

var oneMessage = []Option{WithMessageRateLimit(1, 1)}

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

	logAsyncInPost   = "WARN Async() calls are ignored on HTTP POST (Async requires a WebSocket connection) action="
	logAsyncInUpload = "WARN Async() calls inside an upload handler are ignored (Async is only supported inside action handlers)"
	logAsyncInPush   = "WARN Async() calls inside a dispatched action are ignored (Async is only supported inside action handlers) action="
	logAsyncInMount  = "WARN Async() calls in Mount are ignored (Async is only supported inside action handlers) via="
	logPublishInPush = "ERROR Publish calls inside a dispatched action are ignored (prevents broadcast storms) action="
	logServesPanic   = "net/http: panic serving: boom"
	mountOfPost      = "Mount action"
)

// eachCause is the table. Two faults of today show in many lines, and a later
// phase repairs them. The page that hears a Publish saves its old "stored" again
// (Phase C). An Async over HTTP never runs (Phase E).
func eachCause() []cause {
	generalError := func(text string) string { return firstValues + " general=" + text }
	replyWithError := func(action, text string) string {
		return fmt.Sprintf("reply to %q (n=7): {_general: %s} name= photo= general=%s", action, text, text)
	}
	return []cause{
		// An action.
		{name: "action", over: "socket", before: showErrors, do: onSocket(action("act")), want: effects{
			ran:   []string{"guard act", "Act", "form schema"},
			page:  "count=1 stored=1 synced=1 text=acted async event loading=false",
			this:  []string{`reply to "act" (n=7): count=1 stored=1 synced=1 text=acted loading=true name= photo=`, "push (n=7): text=acted async loading=false", "push: text=acted async event"},
			other: []string{"push: synced=1", "push: text=heard"},
			saved: []string{"stored=1 synced=1", "stored=0 synced=1", "stored=1 synced=1", "stored=1 synced=1"},
		}},
		{name: "action", over: "HTTP", do: overHTTP(action("act")), want: effects{
			ran:   []string{mountOfPost, "guard act", "Act", "form schema"},
			page:  "count=1 stored=1 synced=1 text=acted loading=false",
			this:  []string{`reply to "act": full page`},
			other: []string{"push: synced=1", "push: text=heard"},
			saved: []string{"stored=1 synced=1", "stored=0 synced=1"},
			log:   []string{logAsyncInPost + "act"},
		}},
		// The page gets its own tab sync and its own Publish. Core knows the
		// WebSocket of this page only with the page id of Phase D.
		{name: "action", over: "HTTP beside a socket", before: showErrors, do: overHTTP(action("act")), want: effects{
			ran:   []string{mountOfPost, "guard act", "Act", "form schema", "Mount reconnect"},
			page:  "count=0 stored=0 synced=1 text=heard loading=false",
			this:  []string{`reply to "act": full page`, "push: synced=1 name= photo=", "push: text=heard"},
			other: []string{"push: synced=1", "push: text=heard"},
			saved: []string{"stored=1 synced=1", "stored=0 synced=1", "stored=0 synced=1"},
			log:   []string{logAsyncInPost + "act"},
		}},
		{name: "action", over: "form", do: asForm("act"), want: effects{
			ran:   []string{mountOfPost, "guard act", "Act", "form schema"},
			this:  []string{"303 ./"},
			other: []string{"push: synced=1", "push: text=heard"},
			saved: []string{"stored=1 synced=1", "stored=0 synced=1"},
			log:   []string{logAsyncInPost + "act"},
		}},
		{name: "action that calls TriggerAction", over: "socket", before: showErrors, do: onSocket(action("tell")), want: effects{
			ran:   []string{"guard tell"},
			page:  "count=1 stored=0 synced=0 text=heard loading=false",
			this:  []string{`reply to "tell" (n=7): count=1 name= photo=`, "push (n=7): text=heard"},
			other: []string{"push: text=heard"},
			saved: []string{"stored=0 synced=0", "stored=0 synced=0", "stored=0 synced=0"},
		}},
		// The work still runs, but each action ends "loading". The plan does not
		// speak of this.
		{name: "action during an Async", over: "socket", before: load("async", "error"), do: onSocket(action("submit")), want: effects{
			page: firstValues,
			this: []string{`reply to "submit" (n=7): loading=false`, "push (n=5):"},
			log:  []string{"WARN Async apply failed error=no result"},
		}},

		// An action without a method. "submit" stays without an error.
		{name: "unknown action", over: "socket", before: showErrors, do: onSocket(action("nosuch")), want: effects{
			page:   changesInPhaseB(firstValues, generalError(unknownActionText)),
			errors: changesInPhaseB("", "_general: "+unknownActionText),
			this:   []string{changesInPhaseB(`reply to "nosuch" (n=7): name= photo=`, replyWithError("nosuch", unknownActionText))},
			log:    []string{changesInPhaseB("", logUnknownAction+" action=nosuch")},
		}},
		{name: "unknown action", over: "HTTP", do: overHTTP(action("nosuch")), want: effects{
			ran:    []string{mountOfPost},
			page:   changesInPhaseB(firstValues, generalError(unknownActionText)),
			errors: changesInPhaseB("", "_general: "+unknownActionText),
			this:   []string{changesInPhaseB(`reply to "nosuch": full page`, `reply to "nosuch": {_general: `+unknownActionText+"} full page")},
			log:    []string{changesInPhaseB("", logUnknownAction+" action=nosuch")},
		}},
		{name: "unknown action", over: "form", do: asForm("nosuch"), want: effects{
			ran:  []string{mountOfPost},
			page: changesInPhaseB("", generalError(unknownActionText)),
			this: []string{changesInPhaseB("303 ./", "200 HTML")},
			log:  []string{changesInPhaseB("", logUnknownAction+" action=nosuch")},
		}},
		{name: "submit without a method", over: "socket", before: showErrors, do: onSocket(action("submit")), want: effects{
			page: firstValues,
			this: []string{`reply to "submit" (n=7): name= photo=`},
		}},
		{name: "submit without a method", over: "HTTP", do: overHTTP(action("submit")), want: effects{
			ran:  []string{mountOfPost},
			page: firstValues,
			this: []string{`reply to "submit": full page`},
		}},
		{name: "submit without a method", over: "form", do: asForm(""), want: effects{
			ran:  []string{mountOfPost},
			this: []string{"303 ./"},
		}},
		{name: "action without a name", over: "socket", before: showErrors, do: onSocket(action("")), want: effects{
			page: firstValues,
			this: []string{`reply to "submit" (n=7): name= photo=`},
		}},
		{name: "action without a name", over: "HTTP", do: overHTTP(action("")), want: effects{
			ran:    []string{mountOfPost},
			page:   changesInPhaseB(firstValues, generalError(unknownActionText)),
			errors: changesInPhaseB("", "_general: "+unknownActionText),
			this:   []string{changesInPhaseB(`reply to "": full page`, `reply to "": {_general: `+unknownActionText+"} full page")},
			log:    []string{changesInPhaseB("", logUnknownAction+" action=")},
		}},

		// An action that fails. Its Async and its Stream start, its Publish does not go.
		{name: "action with an error", over: "socket", before: showErrors, do: onSocket(action("break")), want: effects{
			ran:    []string{"guard break", "Break", "form schema"},
			page:   "count=0 stored=0 synced=0 text= async event loading=false photo=no photo",
			errors: "photo: no photo",
			this:   []string{`reply to "break" (n=7): {photo: no photo} loading=true name= photo=no photo`, "push (n=7): text= async loading=false", "push: text= async event"},
			saved:  []string{"stored=0 synced=0", "stored=0 synced=0"},
		}},
		{name: "action with an error", over: "HTTP", do: overHTTP(action("break")), want: effects{
			ran:    []string{mountOfPost, "guard break", "Break", "form schema"},
			page:   firstValues + " photo=no photo",
			errors: "photo: no photo",
			this:   []string{`reply to "break": {photo: no photo} full page`},
			log:    []string{logAsyncInPost + "break"},
		}},
		{name: "action with an error", over: "form", do: asForm("break"), want: effects{
			ran:  []string{mountOfPost, "guard break", "Break", "form schema"},
			page: firstValues + " photo=no photo",
			this: []string{"200 HTML"},
			log:  []string{logAsyncInPost + "break"},
		}},
		{name: "panic", over: "socket", before: showErrors, do: onSocket(action("boom")), want: effects{
			ran:    []string{"guard boom", "Boom"},
			page:   changesInPhaseB("", generalError(panicText)),
			errors: changesInPhaseB("", "_general: "+panicText),
			this:   []string{changesInPhaseB("closed", replyWithError("boom", panicText))},
			log:    []string{changesInPhaseB(logServesPanic, logPanic+" action=boom")},
		}},
		{name: "panic", over: "HTTP", do: overHTTP(action("boom")), want: effects{
			ran:    []string{mountOfPost, "guard boom", "Boom"},
			page:   changesInPhaseB("", generalError(panicText)),
			errors: changesInPhaseB("", "_general: "+panicText),
			this:   []string{changesInPhaseB("no answer", `reply to "boom": {_general: `+panicText+"} full page")},
			log:    []string{changesInPhaseB(logServesPanic, logPanic+" action=boom")},
		}},
		{name: "panic", over: "form", do: asForm("boom"), want: effects{
			ran:  []string{mountOfPost, "guard boom", "Boom"},
			page: changesInPhaseB("", generalError(panicText)),
			this: []string{changesInPhaseB("no answer", "200 HTML")},
			log:  []string{changesInPhaseB(logServesPanic, logPanic+" action=boom")},
		}},

		// The guard says no.
		{name: "guard", over: "socket", before: showErrors, do: refused(errors.New("no right"), onSocket(action("act"))), want: effects{
			ran:    []string{"guard act"},
			page:   generalError("no right"),
			errors: "_general: no right",
			this:   []string{replyWithError("act", "no right")},
		}},
		{name: "guard", over: "HTTP", do: refused(errors.New("no right"), overHTTP(action("act"))), want: effects{
			ran:    []string{mountOfPost, "guard act"},
			page:   generalError("no right"),
			errors: "_general: no right",
			this:   []string{`reply to "act": {_general: no right} full page`},
		}},
		{name: "guard", over: "form", do: refused(errors.New("no right"), asForm("act")), want: effects{
			ran:  []string{mountOfPost, "guard act"},
			page: generalError("no right"),
			this: []string{"200 HTML"},
		}},
		{name: "guard with ErrNotFound", over: "socket", before: showErrors, do: refused(ErrNotFound, onSocket(action("act"))), want: effects{
			ran:    []string{"guard act"},
			page:   generalError("not found"),
			errors: "_general: not found",
			this:   []string{replyWithError("act", "not found")},
		}},
		{name: "guard with ErrNotFound", over: "HTTP", do: refused(ErrNotFound, overHTTP(action("act"))), want: effects{
			ran:  []string{mountOfPost, "guard act"},
			this: []string{"404 404 page not found"},
		}},
		{name: "guard with ErrNotFound", over: "form", do: refused(ErrNotFound, asForm("act")), want: effects{
			ran:  []string{mountOfPost, "guard act"},
			this: []string{"404 404 page not found"},
		}},
		{name: "guard at the start of an upload", over: "socket", before: showErrors, do: refused(errors.New("no right"), onSocket(fmt.Sprintf(startUpload, "photo"))), want: effects{
			ran:    []string{"guard upload_start"},
			page:   firstValues + shownErrors,
			errors: errorList,
			this:   []string{changesInPhaseB("", "upload photo: cat.png is refused: no right")},
			log:    []string{"WARN Upload action error error=no right"},
		}},
		// Decision 8 gives the reason for each file, and decision 13 keeps the status.
		{name: "guard at the start of an upload", over: "HTTP", do: refused(errors.New("no right"), func(b *causeBrowser) {
			b.postJSON(fmt.Sprintf(startUpload, "photo"), uploadPhaseHeader, "start")
		}), want: effects{
			ran:  []string{mountOfPost, "guard upload_start"},
			this: []string{"403 Forbidden"},
		}},

		// The method opens a different page.
		{name: "redirect", over: "socket", before: showErrors, do: onSocket(action("leave")), want: effects{
			ran:    []string{"guard leave"},
			page:   generalError(noContext),
			errors: "_general: " + noContext,
			this:   []string{replyWithError("leave", noContext)},
		}},
		{name: "redirect", over: "HTTP", do: overHTTP(action("leave")), want: effects{
			ran:   []string{mountOfPost, "guard leave"},
			this:  []string{"303 /next"},
			saved: []string{"stored=0 synced=0"},
		}},

		// The template cannot show the new data. The data stays, and the full page
		// that the test asks for has the same error.
		{name: "error in the template", over: "socket", before: showErrors, do: onSocket(action("spoilPage")), want: effects{
			ran:    []string{"guard spoilPage"},
			page:   "count=1 stored=1 synced=1 text=bad loading=false",
			errors: "_general: " + pageErrorText,
			this:   []string{`reply to "spoilPage" (n=7): {_general: ` + pageErrorText + "}"},
			other:  []string{"push: synced=1"},
			saved:  []string{"stored=1 synced=1"},
			log:    []string{"ERROR Template update execution failed " + templateError},
		}},
		{name: "error in the template", over: "HTTP", do: overHTTP(action("spoilPage")), want: effects{
			ran:   []string{mountOfPost, "guard spoilPage"},
			this:  []string{"500 " + pageErrorText},
			other: []string{"push: synced=1"},
			saved: []string{"stored=1 synced=1"},
			log:   []string{"ERROR Template execution failed " + templateError},
		}},

		// The end of an upload. The error of the form stays.
		{name: "end of an upload", over: "socket", before: startSocketUpload("photo"), do: endSocketUpload, want: effects{
			ran:    []string{"guard upload_photo_complete", "UploadPhotoComplete"},
			page:   changesInPhaseB("count=1 stored=1 synced=1 text=1 photo loading=false name=too short", "count=1 stored=1 synced=1 text=1 photo async event loading=false name=too short"),
			errors: "name: too short",
			this: []string{
				changesInPhaseB(`reply to "upload_photo_complete" (n=7): count=1 stored=1 synced=1 text=1 photo photo=`, `reply to "upload_photo_complete" (n=7): count=1 stored=1 synced=1 text=1 photo loading=true photo=`),
				changesInPhaseB("", "push (n=7): text=1 photo async loading=false"),
				changesInPhaseB("", "push: text=1 photo async event"),
			},
			other: []string{"push: synced=1", "push: text=heard"},
			saved: []string{"stored=1 synced=1", "stored=0 synced=1", changesInPhaseB("", "stored=1 synced=1"), changesInPhaseB("", "stored=1 synced=1")},
			log:   []string{changesInPhaseB(logAsyncInUpload, "")},
		}},
		{name: "end of an upload", over: "HTTP", before: startHTTPUpload("photo"), do: endHTTPUpload, want: effects{
			ran:   []string{mountOfPost, "guard upload_photo_complete", "UploadPhotoComplete", changesInPhaseB("form schema", "")},
			page:  "count=1 stored=1 synced=1 text=1 photo loading=false",
			this:  []string{`reply to "upload_photo_complete": full page`},
			other: []string{"push: synced=1", "push: text=heard"},
			saved: []string{"stored=1 synced=1", "stored=0 synced=1"},
			log:   []string{logAsyncInPost + "upload_photo_complete"},
		}},
		{name: "end of an upload without a method", over: "socket", before: startSocketUpload("silent"), do: endSocketUpload, want: effects{
			page:   firstValues + " name=too short",
			errors: "name: too short",
			this:   []string{`reply to "upload_silent_complete" (n=7): photo=`},
		}},
		{name: "end of an upload without a method", over: "HTTP", before: startHTTPUpload("silent"), do: endHTTPUpload, want: effects{
			ran:  []string{mountOfPost},
			page: firstValues,
			this: []string{`reply to "upload_silent_complete": full page`},
		}},
		{name: "end of an upload with an error", over: "socket", before: startSocketUpload("broken"), do: endSocketUpload, want: effects{
			ran:    []string{"guard upload_broken_complete", "Break"},
			page:   changesInPhaseB(firstValues+" name=too short photo=no photo", "count=0 stored=0 synced=0 text= async event loading=false name=too short photo=no photo"),
			errors: "name: too short, photo: no photo",
			this: []string{
				changesInPhaseB(`reply to "upload_broken_complete" (n=7): {photo: no photo} photo=no photo`, `reply to "upload_broken_complete" (n=7): {photo: no photo} loading=true photo=no photo`),
				changesInPhaseB("", "push (n=7): text= async loading=false"),
				changesInPhaseB("", "push: text= async event"),
			},
			saved: []string{changesInPhaseB("", "stored=0 synced=0"), changesInPhaseB("", "stored=0 synced=0")},
			log:   []string{"WARN Upload action failed action=upload_broken_complete error=photo: no photo"},
		}},
		{name: "end of an upload with an error", over: "HTTP", before: startHTTPUpload("broken"), do: endHTTPUpload, want: effects{
			ran:    []string{mountOfPost, "guard upload_broken_complete", "Break", changesInPhaseB("form schema", "")},
			page:   firstValues + " photo=no photo",
			errors: "photo: no photo",
			this:   []string{`reply to "upload_broken_complete": {photo: no photo} full page`},
			log:    []string{logAsyncInPost + "upload_broken_complete"},
		}},

		// A push. The errors of the page go away today, also if the page gets no
		// message, and then the next update removes them.
		{name: "push by Publish", over: "socket", before: showErrors, do: published("act"), want: effects{
			ran:    []string{"Act", "form schema"},
			page:   changesInPhaseB("count=1 stored=1 synced=1 text=acted event loading=false", "count=1 stored=1 synced=1 text=acted event loading=false"+shownErrors),
			errors: changesInPhaseB("", errorList),
			this:   []string{changesInPhaseB("push: count=1 stored=1 synced=1 text=acted name= photo=", "push: count=1 stored=1 synced=1 text=acted"), "push: text=acted event"},
			saved:  []string{"stored=1 synced=1", "stored=1 synced=1"},
			log:    []string{logPublishInPush + "act", logAsyncInPush + "act"},
		}},
		{name: "push by TriggerAction", over: "socket", before: showErrors, do: func(b *causeBrowser) {
			if err := b.app.session.TriggerAction("act", nil); err != nil {
				b.Error(err)
			}
		}, want: effects{
			ran:    []string{"Act", "form schema"},
			page:   changesInPhaseB("count=1 stored=1 synced=1 text=acted event loading=false", "count=1 stored=1 synced=1 text=acted event loading=false"+shownErrors),
			errors: changesInPhaseB("", errorList),
			this:   []string{changesInPhaseB("push: count=1 stored=1 synced=1 text=acted name= photo=", "push: count=1 stored=1 synced=1 text=acted"), "push: text=acted event"},
			other:  []string{"push: count=1 stored=1 synced=1 text=acted", "push: text=acted event"},
			saved:  []string{"stored=1 synced=1", "stored=1 synced=1", "stored=1 synced=1", "stored=1 synced=1"},
			log:    []string{logPublishInPush + "act", logPublishInPush + "act", logAsyncInPush + "act", logAsyncInPush + "act"},
		}},
		{name: "push without a method", over: "socket", before: showErrors, do: published("nosuch"), want: effects{
			page:   changesInPhaseB(firstValues, firstValues+shownErrors),
			errors: changesInPhaseB("", errorList),
		}},
		{name: "push with an error", over: "socket", before: showErrors, do: published("break"), want: effects{
			ran:    []string{"Break", "form schema"},
			page:   changesInPhaseB(firstValues, firstValues+shownErrors),
			errors: changesInPhaseB("", errorList),
			log:    []string{"WARN Dispatched action failed action=break error=photo: no photo"},
		}},
		{name: "push with a panic", over: "socket", before: showErrors, do: published("boom"), want: effects{
			ran:    []string{"Boom"},
			page:   changesInPhaseB("", firstValues+shownErrors),
			errors: changesInPhaseB("", errorList),
			this:   []string{changesInPhaseB("closed", pushPanic)},
			log:    []string{changesInPhaseB(logServesPanic, logPanic+" action=boom")},
		}},
		{name: "push with an error in the template", over: "socket", before: showErrors, do: published("spoilPage"), want: effects{
			page:   "count=1 stored=1 synced=1 text=bad loading=false",
			errors: "_general: " + pageErrorText,
			this:   []string{changesInPhaseB("", brokenPage)},
			saved:  []string{"stored=1 synced=1"},
			log:    []string{"WARN sendUpdate failed during dispatched action action=spoilPage " + templateError},
		}},

		// The result of an Async or an event of a stream.
		{name: "Async result", over: "socket", before: loading("async", ""), do: nothingMore, want: effects{
			page:   "count=1 stored=1 synced=1 text=result loading=false" + shownErrors,
			errors: errorList,
			this:   []string{"push (n=5): count=1 stored=1 synced=1 text=result"},
			other:  []string{"push: synced=1"},
			saved:  []string{"stored=1 synced=1"},
			log:    []string{changesInPhaseB("", logResultAsync), changesInPhaseB("", logResultPublish)},
		}},
		{name: "Async result with an error", over: "socket", before: loading("async", "error"), do: nothingMore, want: effects{
			page:   firstValues + shownErrors,
			errors: errorList,
			this:   []string{"push (n=5):"},
			log:    []string{"WARN Async apply failed error=no result"},
		}},
		{name: "Async result with a panic", over: "socket", before: loading("async", "panic"), do: nothingMore, want: effects{
			page:   firstValues + shownErrors,
			errors: errorList,
			this:   []string{"push (n=5):"},
			log:    []string{"WARN Async apply failed error=Async apply panicked: boom"},
		}},
		{name: "Async result with an error in the template", over: "socket", before: loading("async", "spoil"), do: nothingMore, want: effects{
			page:   "count=1 stored=1 synced=1 text=bad loading=false",
			errors: "_general: " + pageErrorText,
			this:   []string{changesInPhaseB("", brokenPage+" (n=5)")},
			other:  []string{"push: synced=1"},
			saved:  []string{"stored=1 synced=1"},
			log:    []string{"WARN sendUpdate failed during Async completion " + templateError},
		}},
		{name: "event of a stream", over: "socket", before: loading("stream", ""), do: nothingMore, want: effects{
			page:   "count=1 stored=1 synced=1 text=result loading=false" + shownErrors,
			errors: errorList,
			this:   []string{"push: count=1 stored=1 synced=1 text=result"},
			other:  []string{"push: synced=1"},
			saved:  []string{"stored=1 synced=1"},
			log:    []string{changesInPhaseB("", logResultAsync), changesInPhaseB("", logResultPublish)},
		}},
		{name: "event of a stream with an error", over: "socket", before: loading("stream", "error"), do: nothingMore, want: effects{
			page:   firstValues + shownErrors,
			errors: errorList,
			this:   []string{"push:"},
			log:    []string{`WARN Stream apply failed error=stream "events": no result`},
		}},
		{name: "event of a stream with an error in the template", over: "socket", before: loading("stream", "spoil"), do: nothingMore, want: effects{
			page:   "count=1 stored=1 synced=1 text=bad loading=false",
			errors: "_general: " + pageErrorText,
			this:   []string{changesInPhaseB("", brokenPage)},
			other:  []string{"push: synced=1"},
			saved:  []string{"stored=1 synced=1"},
			log:    []string{"WARN sendUpdate failed during Stream completion " + templateError},
		}},

		// Causes that run Mount and no method. The plan keeps them, so a remount and
		// a tab sync still remove the errors of a form.
		{name: "link", over: "socket", before: showErrors, do: mounts("everything", onSocket(action(actionNavigate))), want: effects{
			ran:   []string{"Mount reconnect", "form schema"},
			page:  "count=1 stored=1 synced=1 text=mounted event loading=false",
			this:  []string{`reply to "__navigate__" (n=7): count=1 stored=1 synced=1 text=mounted name= photo=`, "push: text=mounted event"},
			other: []string{"push: synced=1", "push: text=heard"},
			saved: []string{"stored=1 synced=1", "stored=0 synced=1", "stored=1 synced=1"},
			log:   []string{logAsyncInMount + "navigate"},
		}},
		{name: "link with an error in Mount", over: "socket", before: showErrors, do: mounts("error", onSocket(action(actionNavigate))), want: effects{
			ran:    []string{"Mount reconnect"},
			page:   firstValues + " photo=Mount failed",
			errors: "photo: Mount failed",
			this:   []string{`reply to "__navigate__" (n=7): {photo: Mount failed} name= photo=Mount failed`},
		}},
		{name: "link", over: "HTTP", do: overHTTP(action(actionNavigate)), want: effects{
			ran:  []string{mountOfPost},
			this: []string{"400 action __navigate__ is only supported over WebSocket"},
		}},
		{name: "remount", over: "socket", before: showErrors, do: mounts("everything", remount), want: effects{
			ran:   []string{"Mount reconnect", "form schema"},
			page:  "count=1 stored=1 synced=1 text=mounted event loading=false",
			this:  []string{"push: count=1 stored=1 synced=1 text=mounted name= photo=", "push: text=mounted event"},
			saved: []string{"stored=1 synced=1", "stored=1 synced=1"},
			log:   []string{logPublishInPush + "__remount__", logAsyncInMount + "Remount"},
		}},
		{name: "remount with an error in Mount", over: "socket", before: showErrors, do: mounts("error", remount), want: effects{
			ran:  []string{"Mount reconnect"},
			page: firstValues,
			log:  []string{"WARN Dispatched action failed action=__remount__ error=photo: Mount failed"},
		}},
		{name: "tab sync", over: "socket", before: showErrors, do: mounts("everything", func(b *causeBrowser) { b.send("other", action("sync")) }), want: effects{
			ran:   []string{"Mount reconnect", "form schema"},
			page:  "count=1 stored=1 synced=2 text=mounted event loading=false",
			this:  []string{"push: count=1 stored=1 synced=2 text=mounted name= photo=", "push: text=mounted event"},
			other: []string{`reply to "sync" (n=7): synced=1`},
			saved: []string{"stored=0 synced=1", "stored=1 synced=2", "stored=1 synced=2"},
			log:   []string{logPublishInPush + "__sync__", logAsyncInMount + "Sync"},
		}},

		{name: "full page", over: "socket", before: showErrors, do: onSocket(action(actionFull)), want: effects{
			page:   firstValues + shownErrors,
			errors: errorList,
			this:   []string{`reply to "__full__": {` + errorList + "} full page"},
		}},
		{name: "full page", over: "HTTP", do: overHTTP(action(actionFull)), want: effects{
			ran:  []string{mountOfPost},
			this: []string{"400 action __full__ is only supported over WebSocket"},
		}},
		{name: "full page by a GET for JSON", over: "HTTP", do: func(b *causeBrowser) {
			b.keep(b.request(http.MethodGet, "", "Accept", "application/json"))
		}, want: effects{
			ran:   []string{"Mount initial_mount"},
			page:  firstValues,
			this:  []string{`reply to "": full page`},
			saved: []string{"stored=0 synced=0"},
		}},

		{name: "ping", over: "socket", before: showErrors, do: onSocket(ping()), want: effects{
			page:   firstValues + shownErrors,
			errors: errorList,
			this:   []string{"pong"},
		}},
		{name: "ping", over: "HTTP", do: overHTTP(ping()), want: effects{
			ran:  []string{mountOfPost},
			this: []string{"400 action __ping__ is only supported over WebSocket"},
		}},
		{name: "ping during a slow action", over: "socket", do: func(b *causeBrowser) {
			b.send("this", action("slow"))
			synctest.Wait()
			b.send("this", ping())
		}, want: effects{
			ran:   []string{"guard slow"},
			page:  firstValues,
			this:  []string{changesInPhaseB("", "pong"), `reply to "slow" (n=7):`, changesInPhaseB("pong", "")},
			saved: []string{"stored=0 synced=0"},
		}},
		// Today the reader stops when one message waits. The plan does not say how
		// many can wait, so two is the choice of this test.
		{name: "ping during a slow action and two clicks", over: "socket", do: func(b *causeBrowser) {
			for _, message := range []string{action("slow"), action("submit"), action("submit"), ping()} {
				b.send("this", message)
				synctest.Wait()
			}
		}, want: effects{
			ran:   []string{"guard slow"},
			page:  firstValues,
			this:  []string{changesInPhaseB("", "pong"), `reply to "slow" (n=7):`, `reply to "submit" (n=7):`, `reply to "submit" (n=7):`, changesInPhaseB("pong", "")},
			saved: []string{"stored=0 synced=0"},
		}},

		// Each page can send one message in a second.
		{name: "rate limit", over: "socket", opts: oneMessage, before: showNameError, do: onSocket(action("act")), want: effects{
			page:   firstValues + " name=too short",
			errors: "name: too short",
			this:   []string{`reply to "" (n=7): ` + tooMany},
		}},
		{name: "rate limit", over: "HTTP", opts: oneMessage, before: overHTTP(action("showNameError")), do: overHTTP(action("sync")), want: effects{
			ran:   []string{mountOfPost, "guard sync"},
			this:  []string{`reply to "sync": synced=1 name=`},
			other: []string{"push: synced=1"},
			saved: []string{"stored=0 synced=1"},
		}},
		{name: "rate limit for the full page", over: "socket", opts: oneMessage, before: showNameError, do: onSocket(action(actionFull)), want: effects{
			page:   firstValues + " name=too short",
			errors: "name: too short",
			this:   []string{`reply to "__full__" (n=7): ` + tooMany},
		}},
		{name: "rate limit for a ping", over: "socket", opts: oneMessage, before: showNameError, do: onSocket(ping()), want: effects{
			page:   firstValues + " name=too short",
			errors: "name: too short",
			this:   []string{changesInPhaseB(`reply to "": `+tooMany, "pong")},
		}},
		{name: "rate limit for a message that cannot be read", over: "socket", opts: oneMessage, before: showNameError, do: onSocket("nonsense"), want: effects{
			page:   firstValues + " name=too short",
			errors: "name: too short",
			this:   []string{changesInPhaseB(`reply to "": `+tooMany, "")},
			log:    []string{changesInPhaseB("", "WARN Failed to parse message error="+unreadable)},
		}},

		{name: "message that cannot be read", over: "socket", before: showErrors, do: onSocket("nonsense"), want: effects{
			page:   firstValues + shownErrors,
			errors: errorList,
			log:    []string{"WARN Failed to parse message error=" + unreadable},
		}},
		{name: "message that cannot be read", over: "HTTP", do: overHTTP("nonsense"), want: effects{
			ran:  []string{mountOfPost},
			this: []string{"400 " + unreadable},
		}},
	}
}
