package store

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/livetemplate/livetemplate"
	"github.com/livetemplate/livetemplate/internal/testutil"
	"github.com/livetemplate/livetemplate/pubsub"
	"github.com/redis/go-redis/v9"
)

// These tests run a server with core v0.39.12 (folder released) and one with this core beside
// each other. Both have one real Redis, as during an update of an app or after a step back.

type state struct {
	Count int    `lvt:"persist"`
	Note  string `lvt:"persist"`
}

const template = `<p>count-{{.Count}} note-{{.Note}}.</p>`

type controller struct{}

func (controller) Set(s state, ctx *livetemplate.Context) (state, error) {
	s.Count, s.Note = ctx.GetInt("count"), ctx.GetString("note")
	return s, nil
}

func (controller) Add(s state, _ *livetemplate.Context) (state, error) {
	s.Count++
	return s, nil
}

func (controller) SignOut(_ state, ctx *livetemplate.Context) (state, error) {
	return state{}, ctx.EndSession()
}

type header struct{}

func (header) Identify(*http.Request) (string, error) { return "", nil }

func (header) GetSessionGroup(r *http.Request, _ string) (string, error) {
	return r.Header.Get("X-Group"), nil
}

func newApp(store livetemplate.SessionStore, opts ...livetemplate.Option) (http.Handler, error) {
	tmpl, err := livetemplate.New("app", append(opts, livetemplate.WithSessionStore(store), livetemplate.WithAuthenticator(header{}),
		livetemplate.WithParseText(template))...)
	if err != nil {
		return nil, err
	}
	return tmpl.Handle(controller{}, livetemplate.AsState(&state{})), nil
}

func newServer(t *testing.T, store livetemplate.SessionStore) string {
	app, err := newApp(store)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(app)
	t.Cleanup(srv.Close)
	return srv.URL
}

// The test program runs itself as a server with this core, if this variable has the address
// of Redis.
const serverEnv = "STORE_E2E_SERVER"

func serveApp(redisAddr string) error {
	client := redis.NewClient(&redis.Options{Addr: redisAddr})
	app, err := newApp(livetemplate.NewRedisSessionStore(client), livetemplate.WithPubSubBroadcaster(pubsub.NewRedisBroadcaster(client)))
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	fmt.Printf("http://%s\n", listener.Addr())
	return http.Serve(listener, app)
}

// otherServer starts this core in a process of its own.
func otherServer(t *testing.T, redis string) string {
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), program)
	cmd.Env = append(os.Environ(), serverEnv+"="+redis)
	return start(t, cmd)
}

var released = sync.OnceValues(func() (string, error) {
	dir, err := os.MkdirTemp("", "released")
	if err != nil {
		return "", err
	}
	program := filepath.Join(dir, "app")
	build := exec.Command("go", "build", "-o", program, ".")
	build.Dir, build.Env = "released", append(os.Environ(), "GOWORK=off")
	if out, err := build.CombinedOutput(); err != nil {
		return "", fmt.Errorf("%w: %s", err, out)
	}
	return program, nil
})

func TestMain(m *testing.M) {
	if redis := os.Getenv(serverEnv); redis != "" {
		log.Fatal(serveApp(redis))
	}
	code := m.Run()
	if program, err := released(); err == nil {
		_ = os.RemoveAll(filepath.Dir(program))
	}
	os.Exit(code)
}

func releasedServer(t *testing.T, redis string) string {
	program, err := released()
	if err != nil {
		t.Fatal(err)
	}
	page := filepath.Join(t.TempDir(), "app.tmpl")
	if err := os.WriteFile(page, []byte(template), 0o600); err != nil {
		t.Fatal(err)
	}
	return start(t, exec.CommandContext(t.Context(), program, redis, page))
}

// start runs a server until the test ends, and gives the address that it prints.
func start(t *testing.T, cmd *exec.Cmd) string {
	cmd.Stderr = os.Stderr
	out, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Wait() }) // the context of the test ended
	address, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(address)
}

// servers starts both versions with one Redis.
func servers(t *testing.T) (released, now string, client *redis.Client) {
	client = testutil.GetTestRedisClient(t).(*redis.Client)
	return releasedServer(t, client.Options().Addr), newServer(t, livetemplate.NewRedisSessionStore(client)), client
}

func fetch(t *testing.T, method, address string, form url.Values) string {
	t.Helper()
	req, _ := http.NewRequest(method, address, strings.NewReader(form.Encode()))
	req.Header.Set("X-Group", "me")
	req.Header.Set("Accept", "text/html")
	req.Header.Set("Referer", address)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusOK {
		t.Errorf("%s %s: status %d", method, address, res.StatusCode)
	}
	return string(body)
}

var (
	fields   = regexp.MustCompile(`count-(\d+) note-([^.]*)\.`)
	pageName = regexp.MustCompile(`data-lvt-page="([^"]*)"`)
)

func load(t *testing.T, address string) string {
	t.Helper()
	return fields.FindString(fetch(t, "GET", address, nil))
}

func post(t *testing.T, address, action string, count int, note string) string {
	t.Helper()
	return fields.FindString(fetch(t, "POST", address, url.Values{
		"lvt-action": {action}, "count": {fmt.Sprint(count)}, "note": {note}}))
}

func want(t *testing.T, what, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%s: %.60q, want %.60q", what, got, want)
	}
}

// tab is a page with a WebSocket.
type tab struct{ ws *websocket.Conn }

func openTab(t *testing.T, address string) tab {
	t.Helper()
	page := fetch(t, "GET", address, nil)
	address = "ws" + strings.TrimPrefix(address, "http")
	if name := pageName.FindStringSubmatch(page); name != nil {
		address += "?lvt-page=" + url.QueryEscape(name[1])
	}
	ws, _, err := websocket.DefaultDialer.Dial(address, http.Header{"X-Group": {"me"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ws.Close() })
	return tab{ws}.next(t)
}

func (tb tab) next(t *testing.T) tab {
	t.Helper()
	if _, _, err := tb.ws.ReadMessage(); err != nil {
		t.Fatal(err)
	}
	return tb
}

func (tb tab) click(t *testing.T, action string, count int, note string) {
	t.Helper()
	msg, _ := json.Marshal(map[string]any{"action": action, "data": map[string]any{"count": count, "note": note}})
	if err := tb.ws.WriteMessage(websocket.TextMessage, msg); err != nil {
		t.Fatal(err)
	}
	tb.next(t)
}

func TestReleased_Update(t *testing.T) {
	old, now, client := servers(t)
	want(t, "v0.39.12", post(t, old+"/a", "set", 3, "old"), "count-3 note-old.")
	keep, err := client.Dump(t.Context(), "livetemplate:session:me").Result()
	if err != nil {
		t.Fatal(err)
	}
	for what, do := range map[string]func(t *testing.T){
		"a page load": func(t *testing.T) {
			want(t, "the first page", load(t, now+"/a"), "count-3 note-old.")
			want(t, "again", load(t, now+"/a"), "count-3 note-old.")
			want(t, "a different page after it", load(t, now+"/b"), "count-0 note-.")
		},
		"a form": func(t *testing.T) {
			want(t, "the form", post(t, now+"/a", "add", 0, ""), "count-4 note-old.")
			want(t, "a load", load(t, now+"/a"), "count-4 note-old.")
		},
		"a WebSocket": func(t *testing.T) {
			tb := openTab(t, now+"/a")
			tb.click(t, "add", 0, "")
			tb.click(t, "add", 0, "")
			want(t, "a load", load(t, now+"/a"), "count-5 note-old.")
		},
		"v0.39.12 saves again": func(t *testing.T) {
			tb := openTab(t, now+"/a")
			want(t, "v0.39.12", post(t, old+"/a", "set", 7, "again"), "count-7 note-again.")
			want(t, "the new version", load(t, now+"/a"), "count-7 note-again.")
			tb.click(t, "set", 8, "tab")
			want(t, "after a click", load(t, now+"/a"), "count-8 note-tab.")
		},
	} {
		if err := client.RestoreReplace(t.Context(), "livetemplate:session:me", 0, keep).Err(); err != nil {
			t.Fatal(err)
		}
		now = newServer(t, livetemplate.NewRedisSessionStore(client)) // it started again
		t.Run(what, do)
	}
}

// After a step back, v0.39.12 reads the page that was saved last. If the app then gets the new
// version again, it reads what v0.39.12 wrote.
func TestReleased_StepBack(t *testing.T) {
	_, now, client := servers(t)
	long := strings.Repeat("x", 70<<10)
	for name, note := range map[string]string{"small": "b", "above 2 KB": strings.Repeat("b", 3000)} {
		t.Run(name, func(t *testing.T) {
			client.FlushAll(t.Context())
			load(t, now+"/a")
			post(t, now+"/a", "set", 1, "a")
			load(t, now+"/b")
			post(t, now+"/b", "set", 2, note)
			old := releasedServer(t, client.Options().Addr)
			want(t, "v0.39.12", load(t, old+"/b"), "count-2 note-"+note+".")
			want(t, "v0.39.12", post(t, old+"/b", "add", 0, ""), "count-3 note-"+note+".")
			want(t, "the new version", load(t, now+"/b"), "count-3 note-"+note+".")
		})
	}
	t.Run("above 64 KB", func(t *testing.T) {
		client.FlushAll(t.Context())
		load(t, now+"/a")
		post(t, now+"/a", "set", 1, long)
		load(t, now+"/b")
		want(t, "the new version", post(t, now+"/b", "set", 2, "b"), "count-2 note-b.")
		old := releasedServer(t, client.Options().Addr)
		want(t, "v0.39.12", load(t, old+"/a"), "count-1 note-"+long+".")
	})
}

// Both versions run at the same time, and the steps have a random order. The new version shows
// each save of both versions, and it gives no error.
func TestReleased_SideBySide(t *testing.T) {
	old, now, client := servers(t)
	var log strings.Builder
	usual := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelWarn})))
	defer slog.SetDefault(usual)
	for trial := range 40 {
		random := rand.New(rand.NewPCG(uint64(trial), 7))
		client.FlushAll(t.Context())
		paths := []string{"/a", "/b"}
		tabs := map[string]tab{}
		for _, path := range paths {
			tabs[now+path], tabs[old+path] = openTab(t, now+path), openTab(t, old+path)
		}
		steps := ""
		for n := range 12 {
			server := []string{now, old}[random.IntN(2)]
			path := paths[random.IntN(2)]
			note := fmt.Sprint("n", n)
			if random.IntN(3) == 0 {
				note += strings.Repeat("l", 3000)
			}
			value := fmt.Sprintf("count-%d note-%s.", n, note)
			way := random.IntN(2)
			steps += fmt.Sprintf(" %d:%t%s-%d", n, server == now, path, way)
			if way == 0 {
				load(t, server+path) // a form without JavaScript belongs to the page that was opened last
				want(t, "the answer after"+steps, post(t, server+path, "set", n, note), value)
			} else {
				tabs[server+path].click(t, "set", n, note)
			}
			if random.IntN(2) == 0 { // a load also saves, so not after each step
				want(t, "the new version after"+steps, load(t, now+path), value)
			}
			if t.Failed() {
				return
			}
		}
	}
	if log.Len() > 0 {
		t.Errorf("the new version writes to the log: %.2000s", log.String())
	}
}

// A mark or a page of a user of the new version is no session for v0.39.12, and it changes
// nothing if both versions list the sessions.
func TestReleased_List(t *testing.T) {
	_, now, client := servers(t)
	post(t, now+"/a", "set", 1, "a")
	store := livetemplate.NewRedisSessionStore(client)
	if names, err := store.List(context.Background()); err != nil || len(names) != 1 || names[0] != "me" {
		t.Errorf("%v %v", names, err)
	}
}

// closeCode waits for the end of the WebSocket.
func (tb tab) closeCode(t *testing.T) int {
	t.Helper()
	_ = tb.ws.SetReadDeadline(time.Now().Add(10 * time.Second))
	for {
		_, _, err := tb.ws.ReadMessage()
		if closed := new(websocket.CloseError); errors.As(err, &closed) {
			return closed.Code
		}
		if err != nil {
			t.Error(err)
			return 0
		}
	}
}

// Two processes with this core and one with v0.39.12 have one Redis. A sign-out on one server
// closes the tabs on the other one. v0.39.12 does not know the message, so its tab stays open
// and works.
func TestEndSession_RealServers(t *testing.T) {
	addr := testutil.GetTestRedisClient(t).(*redis.Client).Options().Addr
	old, now, far := releasedServer(t, addr), otherServer(t, addr), otherServer(t, addr)
	oldTab := openTab(t, old+"/old")
	for name, addresses := range map[string][2]string{"one way": {now, far}, "the other way": {far, now}} {
		t.Run(name, func(t *testing.T) {
			own, other := openTab(t, addresses[0]+"/"), openTab(t, addresses[1]+"/other")
			other.click(t, "set", 7, "private")
			own.click(t, "signOut", 0, "")
			if code := other.closeCode(t); code != livetemplate.WSCloseSessionEnded {
				t.Errorf("the close code is %d", code)
			}
			want(t, "the next person", load(t, addresses[1]+"/other"), "count-0 note-.")
			own.click(t, "set", 1, "next") // still open
			want(t, "the next click", load(t, addresses[1]+"/"), "count-1 note-next.")
		})
	}
	oldTab.click(t, "set", 3, "old")
	want(t, "v0.39.12 works on", load(t, old+"/old"), "count-3 note-old.")
}
