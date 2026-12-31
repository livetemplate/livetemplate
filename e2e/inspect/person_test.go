package inspect

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/chromedp/chromedp"
	lt "github.com/livetemplate/livetemplate"
	"github.com/livetemplate/livetemplate/pubsub"
	"github.com/redis/go-redis/v9"
)

// The two sides of one rule: a page goes if a different person comes to the browser, and it keeps
// the typed text if the same person stays. Each seed takes random steps of Alice, Bob and guests in
// one Chrome, with two server processes. After each step, TestPerson looks at all tabs:
//
//  1. No tab shows a text of a person who left, and no action ran with a text of a different person.
//  2. The text that the person typed is still in its field, if he did not sign out.
//
// PERSON_SEEDS=10-40 runs other seeds.

type personState struct {
	User string
	Note string `lvt:"persist"`
}

type personCtrl struct {
	auth  *lt.CookieAuthenticator
	redis *redis.Client
}

func (c personCtrl) Mount(s personState, ctx *lt.Context) (personState, error) {
	s.User = ctx.UserID()
	return s, nil
}

func (c personCtrl) Save(s personState, ctx *lt.Context) (personState, error) {
	s.Note = ctx.GetString("note")
	return s, c.redis.RPush(context.Background(), "runs", ctx.UserID()+"|"+s.Note).Err()
}

func (c personCtrl) SignIn(s personState, ctx *lt.Context) (personState, error) {
	if err := c.auth.SignIn(ctx, ctx.GetString("token")); err != nil {
		return s, err
	}
	return s, ctx.Redirect("/p0", http.StatusSeeOther)
}

func (c personCtrl) SignOut(_ personState, ctx *lt.Context) (personState, error) {
	if err := c.auth.SignOut(ctx); err != nil {
		return personState{}, err
	}
	return personState{}, ctx.Redirect("/p0", http.StatusSeeOther)
}

const personPage = `<!DOCTYPE html><html><head><title>Page of {{.User}}</title></head><body data-lvt-heartbeat-ms="1000">
<b>{{.User}}</b> <p>{{.Note}}</p>
<form method="post" name="save"><input name="note"><button name="save">Save</button></form>
<form method="post" name="signIn" lvt-form:no-intercept><input name="token"><button name="signIn">In</button></form>
<form method="post" name="signOut" lvt-form:no-intercept><button name="signOut">Out</button></form>
<script src="/client.js"></script></body></html>`

// TestPersonServer is a server of TestPerson, in a process of its own.
func TestPersonServer(t *testing.T) {
	store := os.Getenv("PERSON_REDIS")
	if store == "" {
		t.Skip("only TestPerson starts it")
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn})))
	client := redis.NewClient(&redis.Options{Addr: store})
	auth := lt.NewCookieAuthenticator("login", func(ctx context.Context, token string) (string, error) {
		user, err := client.Get(ctx, "login:"+token).Result()
		if err == redis.Nil {
			return "", nil
		}
		return user, err
	})
	page := personPage
	if os.Getenv("PERSON_HTTP") != "" { // else a WebSocket cannot write the cookie of a login
		page = strings.ReplaceAll(page, " lvt-form:no-intercept", "")
	}
	opts := []lt.Option{lt.WithParseText(page), lt.WithPermissiveOriginCheck(), lt.WithAuthenticator(auth), lt.WithSessionStore(lt.NewRedisSessionStore(client))}
	if os.Getenv("PERSON_TELLS") != "" {
		opts = append(opts, lt.WithPubSubBroadcaster(pubsub.NewRedisBroadcaster(client)))
	}
	if os.Getenv("PERSON_HTTP") != "" {
		opts = append(opts, lt.WithWebSocketDisabled())
	}
	app, err := lt.New("person", opts...)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("/", app.Handle(personCtrl{auth, client}, lt.AsState(&personState{})))
	serveClient(mux, clientBundle(t))
	mux.HandleFunc("/favicon.ico", http.NotFound)
	mux.HandleFunc("/plain", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, "<!DOCTYPE html><h1>plain</h1>")
	})
	// The handlers of the app, which tell core only that a session ends.
	mux.HandleFunc("/login", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "login", Value: r.FormValue("token"), Path: "/"})
		lt.EndSession(w, r)
		http.Redirect(w, r, r.FormValue("to"), http.StatusSeeOther)
	})
	mux.HandleFunc("/logout", func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie("login"); err == nil && r.FormValue("first") != "" {
			_ = client.Del(r.Context(), "login:"+c.Value).Err()
		}
		http.SetCookie(w, &http.Cookie{Name: "login", Path: "/", MaxAge: -1})
		lt.EndSession(w, r)
		http.Redirect(w, r, r.FormValue("to"), http.StatusSeeOther)
	})
	srv := httptest.NewServer(mux)
	fmt.Println("ADDRESS " + srv.URL)
	_, _ = io.Copy(io.Discard, os.Stdin)
	os.Exit(0) // a restart does not wait for anything
}

type personServers struct {
	t     *testing.T
	env   []string
	now   atomic.Pointer[url.URL] // the one that gets the requests
	all   [2]*url.URL
	stops [2]func()
	hold  atomic.Int64 // milliseconds that the answer of the next sign-in or sign-out waits
	slow  sync.Map     // the paths whose first page load is slow, with the milliseconds
	log   lockedText
}

type lockedText struct {
	mu   sync.Mutex
	text bytes.Buffer
}

func (l *lockedText) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.Write(p)
}

func (l *lockedText) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.String()
}

func (s *personServers) start(i int) {
	s.t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestPersonServer$")
	cmd.Env = append(os.Environ(), s.env...)
	cmd.Stderr = &s.log
	in, _ := cmd.StdinPipe()
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		s.t.Fatal(err)
	}
	s.stops[i] = sync.OnceFunc(func() { _ = cmd.Process.Kill(); _ = in.Close(); _ = cmd.Wait() })
	s.t.Cleanup(s.stops[i])
	for lines := bufio.NewScanner(out); lines.Scan(); {
		if address, ok := strings.CutPrefix(lines.Text(), "ADDRESS "); ok {
			s.all[i], _ = url.Parse(address)
			return
		}
	}
	s.t.Fatal("the server did not start: ", s.log.String())
}

func (s *personServers) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	to := s.now.Load()
	proxy := &httputil.ReverseProxy{
		ErrorLog: slog.NewLogLogger(slog.DiscardHandler, 0),
		Rewrite:  func(p *httputil.ProxyRequest) { p.SetURL(to); p.Out.Host = p.In.Host },
	}
	ends := strings.HasPrefix(r.URL.Path, "/log")
	from := time.Now()
	proxy.ModifyResponse = func(res *http.Response) error {
		defer func() {
			_, _ = fmt.Fprintf(&s.log, "%s to %s: %s %s of %s with %s gives %d, session %q, cookies %.60q\n", from.Format("05.000"), time.Now().Format("05.000"),
				r.Method, r.URL.Path, r.Header.Get("X-Lvt-Page"), r.Header.Get("Cookie"), res.StatusCode, res.Header.Get("X-Lvt-Ended"), res.Header["Set-Cookie"])
		}()
		if ends || r.Method == http.MethodPost && strings.Contains(strings.Join(res.Header["Set-Cookie"], " "), "login=") {
			time.Sleep(time.Duration(s.hold.Swap(0)) * time.Millisecond)
		}
		return nil
	}
	if ms, ok := s.slow.LoadAndDelete(r.URL.Path); ok {
		w = lateWriter{w, time.Now().Add(time.Duration(ms.(int)) * time.Millisecond)}
	}
	proxy.ServeHTTP(w, r)
}

// lateWriter sends the answer later. The server made it at once.
type lateWriter struct {
	http.ResponseWriter
	at time.Time
}

func (w lateWriter) WriteHeader(status int) {
	time.Sleep(time.Until(w.at))
	w.ResponseWriter.WriteHeader(status)
}

type personTab struct {
	ctx   context.Context
	path  string
	text  string // what the field must have, or ""
	user  string // whose page it is
	away  bool   // it shows a page without core
	label string // of the person who typed
}

// personWalk is the model: who is at the browser, and what each tab must have.
type personWalk struct {
	*testing.T
	b       *endBrowser
	s       *personServers
	redis   *miniredis.Miniredis
	rnd     *rand.Rand
	http    bool // no WebSocket
	tells   bool // the servers tell each other
	tabs    []*personTab
	user    string   // by the login cookie
	expired bool     // the login ran out
	labels  []string // the texts of these belong to the person at the browser
	guests  int
	n       int // of texts and logins
	runs    int // that it looked at
	steps   []string
}

const personView = `(()=>{
	const w = document.querySelector("[data-lvt-id]");
	const hidden = !!w && getComputedStyle(w).visibility === "hidden";
	const fields = [...document.querySelectorAll("input")].map(i => i.value).join(" ");
	return {hidden, shows: hidden ? document.title : document.title + " " + document.body.innerText + " " + fields,
		typed: document.querySelector("[name=note]")?.value ?? "", user: document.querySelector("b")?.textContent ?? "none"};
})()`

type personSees struct {
	Hidden             bool
	Shows, Typed, User string
}

func (w *personWalk) see(tb *personTab) (sees personSees) {
	for range 20 { // the page can load just now
		ctx, cancel := context.WithTimeout(tb.ctx, 3*time.Second)
		err := chromedp.Run(ctx, chromedp.Evaluate(personView, &sees))
		cancel()
		if err == nil {
			return sees
		}
		time.Sleep(50 * time.Millisecond)
	}
	w.Fatalf("no answer of %s", tb.path)
	return sees
}

func (w *personWalk) ready() string {
	shows := `&&!!document.querySelector("b")&&getComputedStyle(document.querySelector("b")).visibility!=="hidden"`
	if w.http {
		return `!!window.liveTemplateClient&&liveTemplateClient.isReady()` + shows
	}
	return clientReady + shows
}

func (w *personWalk) newGuest() {
	w.guests++
	w.user, w.expired, w.labels = "", false, []string{fmt.Sprintf("GUEST%d.", w.guests)}
}

func (w *personWalk) owner() string { // of a page that opens now
	if w.expired {
		return ""
	}
	return w.user
}

func (w *personWalk) label() string {
	if w.owner() == "" {
		return w.labels[len(w.labels)-1]
	}
	return w.user + "."
}

func (w *personWalk) other(not *personTab) *personTab {
	open := slices.DeleteFunc(slices.Clone(w.tabs), func(tb *personTab) bool { return tb == not || tb.away })
	if len(open) == 0 {
		return nil
	}
	return open[w.rnd.IntN(len(open))]
}

// open opens n new tabs at the same moment, and types in each one as soon as its page is there. If
// there are several, their pages come one after the other, so the last one brings the last cookies.
func (w *personWalk) open(n int) {
	var all sync.WaitGroup
	for range n {
		w.n++
		ctx, cancel := chromedp.NewContext(w.b.first)
		w.Cleanup(cancel)
		tb := &personTab{ctx: ctx, path: fmt.Sprintf("/p%d", w.n), user: w.owner()}
		w.tabs = append(w.tabs, tb)
		if err := chromedp.Run(ctx); err != nil {
			w.Fatal(err)
		}
		w.n++
		tb.label = w.label()
		tb.text = fmt.Sprintf("%s%d", tb.label, w.n)
		if n > 1 {
			w.s.slow.Store(tb.path, w.rnd.IntN(1500))
		}
		all.Go(func() {
			_ = chromedp.Run(ctx, chromedp.Navigate(w.b.base+tb.path), chromedp.Evaluate(`(()=>{
				const field = document.querySelector("[name=note]");
				field.value = "`+tb.text+`";
				field.dispatchEvent(new Event("input", {bubbles: true}));
			})()`, nil))
		})
	}
	all.Wait()
	for _, tb := range w.tabs[len(w.tabs)-n:] {
		waitFor(w.T, tb.ctx, tb.path, w.ready())
	}
}

// wantReady also waits until the page is of the person that the model says. The page of the last one
// can still show for a moment.
func (w *personWalk) wantReady(tb *personTab) {
	w.Helper()
	user := strconv.Quote(tb.user)
	waitFor(w.T, tb.ctx, tb.path+" of "+user, w.ready()+`&&document.querySelector("b").textContent===`+user)
}

func (w *personWalk) typeIn(tb *personTab) {
	w.n++
	w.wantReady(tb)
	tb.label = w.label()
	if tb.user != "" {
		tb.label = tb.user + "."
	}
	tb.text = fmt.Sprintf("%s%d", tb.label, w.n)
	w.b.run(tb.ctx, chromedp.Evaluate(`document.querySelector("[name=note]").value=""`, nil), chromedp.SendKeys("[name=note]", tb.text))
}

// save clicks, and does not wait.
func (w *personWalk) save(tb *personTab) {
	w.b.run(tb.ctx, chromedp.Evaluate(`document.querySelector("[name=save] button")?.click()`, nil))
}

// change signs in as user, or out with "". In a tab that waits, the person does something before
// the answer arrives.
func (w *personWalk) change(user string) string {
	w.n++
	token, how, isSlow := fmt.Sprintf("t%d", w.n), "", w.rnd.IntN(3) == 0
	if user != "" {
		w.redis.Set("login:"+token, user) //nolint:errcheck
	}
	at := w.tabs[0]
	if w.expired && at.user != "" && !at.away { // the page of a login that ran out takes no action
		w.b.run(at.ctx, chromedp.Navigate(w.b.base+at.path))
	}
	var do chromedp.Action
	to := "/p0"
	if w.tells && !w.http && w.rnd.IntN(2) == 0 {
		to = "/plain" // no page there can tell the other tabs
	}
	switch isAction := w.rnd.IntN(2) == 0 && !at.away; {
	case user == "" && isAction:
		how, do = "the action SignOut", chromedp.Evaluate(`document.querySelector("[name=signOut] button").click()`, nil)
	case user == "":
		how = "/logout to " + to
		first := ""
		if w.rnd.IntN(2) == 0 {
			first = "&first=1"
			how += ", store first"
		}
		do = chromedp.Evaluate(`void(location.href="/logout?to=`+to+first+`")`, nil)
	case isAction:
		how, do = "the action SignIn", chromedp.Evaluate(`document.querySelector("[name=token]").value="`+token+`";document.querySelector("[name=signIn] button").click()`, nil)
	default:
		how, do = "/login to "+to, chromedp.Evaluate(`void(location.href="/login?token=`+token+`&to=`+to+`")`, nil)
	}
	if strings.HasPrefix(how, "the action") {
		to = "/p0"
		waitFor(w.T, at.ctx, at.path, w.ready())
	}
	if isSlow {
		w.s.hold.Store(2000)
	}
	w.b.run(at.ctx, do)
	var touched *personTab
	if tb := w.other(at); isSlow && tb != nil {
		touched = tb
		time.Sleep(400 * time.Millisecond)
		switch w.rnd.IntN(3) {
		case 0:
			how += ", and a click in " + tb.path + " before the answer"
			w.save(tb)
		case 1:
			how += ", and F5 in " + tb.path + " before the answer"
			tb.text = ""
			_ = chromedp.Run(tb.ctx, chromedp.Navigate(w.b.base+tb.path))
		default:
			how += ", and " + tb.path + " wakes before the answer"
			w.wake(tb)
		}
		if w.tells && !w.http && strings.HasPrefix(how, "/log") {
			w.wantHidden(at, tb)
		}
	}
	isSame := user != "" && user == w.user
	for _, tb := range w.tabs {
		if isSame && tb.user == user && tb != at {
			continue // the text stays, or it went out
		}
		tb.text = ""
		if !tb.away {
			tb.user = user
		}
	}
	at.path, at.away, at.user = to, to == "/plain", user
	switch {
	case user == "":
		w.newGuest()
	case isSame:
		w.expired = false
	case w.user == "":
		w.user, w.labels = user, append(w.labels, user+".")
	default:
		w.user, w.expired, w.labels = user, false, []string{user + "."}
	}
	is := `location.pathname==="/plain"`
	if to != "/plain" {
		is = `location.pathname==="/p0"&&document.querySelector("b")?.textContent===` + strconv.Quote(user) + `&&` + w.ready()
	}
	waitFor(w.T, at.ctx, "the page after "+how, is)
	if touched != nil && touched.text != "" {
		w.wantArrived(touched)
	}
	return how
}

// wantHidden: the session is over and nobody has the answer yet, so no tab shows its page. The
// person loaded or used the tab touched just now.
func (w *personWalk) wantHidden(at, touched *personTab) {
	w.Helper()
	time.Sleep(600 * time.Millisecond)
	for _, tb := range w.tabs {
		if tb == at || tb == touched || tb.away {
			continue
		}
		if sees := w.see(tb); !sees.Hidden {
			w.fail("%s shows its page before the answer: %+v", tb.path, sees)
		}
	}
}

func (w *personWalk) wake(tb *personTab) {
	w.b.run(tb.ctx, chromedp.Evaluate(`void(dispatchEvent(new PageTransitionEvent("pageshow",{persisted:true})))`, nil))
}

func (w *personWalk) saved() []string {
	runs, _ := w.redis.List("runs")
	return runs
}

// wantArrived: the text is at the server, or it is still in the field.
func (w *personWalk) wantArrived(tb *personTab) {
	w.Helper()
	text := tb.text
	tb.text = ""
	for range 80 {
		if slices.Contains(w.saved(), tb.user+"|"+text) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	if sees := w.see(tb); sees.Typed != text {
		w.fail("%s: the text %q did not arrive, and is gone: %+v", tb.path, text, sees)
	}
}

func (w *personWalk) fail(format string, args ...any) {
	w.Helper()
	w.Fatalf(format, args...)
}

var allLabels = []string{"ALICE.", "BOB."}

// check looks at both sides, in all tabs.
func (w *personWalk) check() {
	w.Helper()
	foreign := func(text string) string {
		for _, l := range append(slices.Clone(allLabels), guestLabels(w.guests)...) {
			if strings.Contains(text, l) && !slices.Contains(w.labels, l) {
				return l
			}
		}
		for _, user := range allLabels {
			if name := strings.TrimSuffix(user, "."); strings.Contains(text, "Page of "+name) && name != w.user {
				return name
			}
		}
		return ""
	}
	from := time.Now()
	for _, tb := range w.tabs {
		for {
			sees := w.see(tb)
			label := foreign(sees.Shows)
			lost := tb.text != "" && !tb.away && sees.Typed != tb.text
			if label == "" && !lost && !(tb.text != "" && sees.Hidden) {
				break
			}
			if time.Since(from) > 4*time.Second || lost && !sees.Hidden && sees.Typed != "" {
				if lost {
					w.fail("%s of %q lost the text %q: %+v", tb.path, tb.user, tb.text, sees)
				}
				w.fail("%s shows a text of %s to %q: %+v", tb.path, label, w.labels, sees)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	all := w.saved()
	for _, run := range all[w.runs:] {
		user, text, _ := strings.Cut(run, "|")
		label, _, _ := strings.Cut(text, ".")
		if text != "" && label != user && (user != "" || !strings.HasPrefix(label, "GUEST")) {
			w.fail("a text of %s ran as %q", label, user)
		}
	}
	w.runs = len(all)
}

func guestLabels(n int) (labels []string) {
	for i := range n {
		labels = append(labels, fmt.Sprintf("GUEST%d.", i+1))
	}
	return labels
}

func (w *personWalk) step() string {
	tb := w.other(nil)
	switch k := w.rnd.IntN(20); {
	case k < 3 && len(w.tabs) < 9:
		n := []int{1, 5}[w.rnd.IntN(2)]
		w.open(n)
		return fmt.Sprintf("open %d tabs", n)
	case k < 6 && tb != nil:
		w.typeIn(tb)
		return "type in " + tb.path
	case k < 8 && tb != nil && tb.text != "" && (!w.expired || tb.user == ""):
		w.save(tb)
		w.wantArrived(tb)
		return "save in " + tb.path
	case k < 11 && w.user != "":
		return "sign in again as " + w.user + ": " + w.change(w.user)
	case k < 13:
		user := map[string]string{"": "ALICE", "ALICE": "BOB", "BOB": "ALICE"}[w.user]
		return "sign in as " + user + ": " + w.change(user)
	case k < 15 && w.user != "":
		return "sign out: " + w.change("")
	case k == 15 && w.owner() != "":
		w.settle()
		for _, key := range w.redis.Keys() {
			if strings.HasPrefix(key, "login:") {
				w.redis.Del(key)
			}
		}
		w.guests++
		w.expired, w.labels = true, append(w.labels, fmt.Sprintf("GUEST%d.", w.guests))
		return "the login runs out"
	case k == 16:
		w.leavesServer()
		i := w.rnd.IntN(2)
		if w.s.now.Load() == w.s.all[i] {
			i = 1 - i
		}
		old := 1 - i
		w.s.now.Store(w.s.all[i])
		return fmt.Sprintf("the proxy goes from server %d to %d", old, i)
	case k == 17:
		w.leavesServer()
		i := slices.Index(w.s.all[:], w.s.now.Load())
		w.s.stops[i]()
		w.s.start(i)
		w.s.now.Store(w.s.all[i])
		w.settle()
		return fmt.Sprintf("server %d starts again", i)
	case k == 18 && tb != nil:
		w.dropExpired(tb)
		w.wake(tb)
		return tb.path + " wakes"
	case tb != nil && tb != w.tabs[0]:
		w.b.run(tb.ctx, chromedp.Navigate(w.b.base+"/plain"))
		tb.text, tb.away = "", true
		return tb.path + " goes to a page without core"
	}
	for _, tb := range w.tabs[1:] {
		if tb.away {
			_ = chromedp.Run(tb.ctx, chromedp.Evaluate(`history.back()`, nil))
			waitFor(w.T, tb.ctx, tb.path, w.ready())
			tb.away, tb.user = false, w.owner()
			w.typeIn(tb) // the page of the memory of the browser must not mix it
			return "Back to " + tb.path
		}
	}
	return ""
}

// leavesServer: each tab connects again, and a login that ran out does not open a page.
func (w *personWalk) leavesServer() {
	w.settle()
	for _, tb := range w.tabs {
		w.dropExpired(tb)
	}
}

// settle waits until each tab has its person and its connection. A page whose first connection fails works as
// without a WebSocket, and then it hears of a sign-out only at its next click.
func (w *personWalk) settle() {
	for _, tb := range w.tabs {
		if !tb.away {
			w.wantReady(tb)
		}
	}
}

// dropExpired: a tab with a WebSocket connects again, and core sees that the login ran out.
func (w *personWalk) dropExpired(tb *personTab) {
	if w.expired && tb.user != "" && !w.http {
		tb.text, tb.user = "", ""
	}
}

func personSeeds(t *testing.T) (from, to int) {
	first, last, _ := strings.Cut(cmp.Or(os.Getenv("PERSON_SEEDS"), "1-4"), "-")
	from, err := strconv.Atoi(first)
	to, err2 := strconv.Atoi(cmp.Or(last, first))
	if err != nil || err2 != nil {
		t.Fatal("PERSON_SEEDS: ", first, last)
	}
	return from, to
}

func TestPerson(t *testing.T) {
	clientBundle(t)
	done := map[string]int{}
	from, to := personSeeds(t)
	for seed := from; seed <= to; seed++ {
		t.Run(fmt.Sprintf("seed %d", seed), func(t *testing.T) {
			store := miniredis.RunT(t)
			w := &personWalk{T: t, redis: store, rnd: rand.New(rand.NewPCG(uint64(seed), 7)), http: seed%4 == 0, tells: seed%2 == 1}
			w.s = &personServers{t: t, env: []string{"PERSON_REDIS=" + store.Addr()}}
			if w.http {
				w.s.env = append(w.s.env, "PERSON_HTTP=1")
			}
			if w.tells {
				w.s.env = append(w.s.env, "PERSON_TELLS=1")
			}
			w.s.start(0)
			w.s.start(1)
			w.s.now.Store(w.s.all[0])
			w.b = &endBrowser{t: t, base: strings.TrimSuffix(serve(t, w.s), "/")}
			w.b.first, _ = startTabFor(t, 10*time.Minute, w.s.log.String)
			t.Cleanup(func() {
				if t.Failed() {
					t.Logf("the steps before the fault:\n  %s", strings.Join(w.steps, "\n  "))
				}
			})
			w.newGuest()
			w.open(5) // the first visit
			w.tabs[0].path = "/p1"
			w.steps = append(w.steps, fmt.Sprintf("five first tabs, without a WebSocket %v, the servers tell each other %v", w.http, w.tells))
			w.check()
			for len(w.steps) < 16 {
				did := w.step()
				if did == "" {
					continue
				}
				w.steps = append(w.steps, did)
				kind, _, _ := strings.Cut(did, " /p")
				done[strings.Split(kind, ",")[0]]++
				w.check()
			}
		})
	}
	kinds := slices.Sorted(maps.Keys(done))
	for i, k := range kinds {
		kinds[i] = fmt.Sprintf("%d x %s", done[k], k)
	}
	t.Logf("the steps: %s", strings.Join(kinds, "; "))
}
