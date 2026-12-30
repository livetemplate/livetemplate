package livetemplate

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/livetemplate/livetemplate/internal/upload"
	"github.com/livetemplate/livetemplate/pubsub"
)

// oldPage gives a page of the first person that did not hear of the sign-out: "loaded" never
// connected, and "connected" lost its WebSocket.
func oldPage(t *testing.T, s *endServer, path, how string) *browserPage {
	t.Helper()
	page := loadPageOf(t, s.Server, path, "g1")
	if how == "connected" {
		own := page.connect(t, path)
		conn := s.h.registry.GetByGroup("g1")[0]
		_ = own.ws.Close()
		receive(t, "the end of the connection", conn.Left())
	}
	return page
}

// A tab sleeps or has no network while the user signs out in a different tab. It can have text
// that nobody sent. So core serves this page no more: not the next person of the same browser,
// also with a login that has a session of its own, and not on a server that heard nothing.
func TestEndSession_OldPage(t *testing.T) {
	for _, count := range []int{1, 2} {
		for _, how := range []string{"loaded", "connected"} {
			for _, group := range []string{"g1", "g2"} {
				for _, ends := range []bool{true, false} {
					t.Run(fmt.Sprintf("%d servers/%s/the next person has %s/sign-out %v", count, how, group, ends), func(t *testing.T) {
						here := newEndServer(t, nil)
						there := here
						if count == 2 {
							here, there = endServers(t, false)
						}
						if group == "g2" { // the next person was here before, so his fields are older than the page
							loadPageOf(t, there.Server, "/other", group).connect(t, "/other").do(t, "set", "theme", "old")
						}
						page := oldPage(t, there, "/other", how)
						if ends {
							_, own := here.open(t, "/")
							own.do(t, "signOut", "", nil)
						}
						page.group = group
						if !ends { // the control: without a sign-out all of this works
							wantIn(t, "a click over HTTP", page.post(t, "/other", "set", "text", "x"), "text-x")
							page.connect(t, "/other").do(t, "set", "text", "x")
							return
						}
						next := loadPageOf(t, there.Server, "/other", group).connect(t, "/other")
						next.do(t, "set", "note", "next")
						page.wantGone(t, http.MethodPost, "set")
						res, _ := page.do(t, http.MethodHead, "/other?"+pageParam+"="+page.token, nil, http.Header{})
						if res.Header.Get(endedHeader) == "" || res.StatusCode != http.StatusOK {
							t.Errorf("HEAD of an old page: %v", res)
						}
						res, body := page.do(t, http.MethodGet, "/other?"+pageParam+"="+page.token, nil, http.Header{"Accept": {"application/json"}})
						if res.StatusCode != http.StatusGone || res.Header.Get(endedHeader) == "" {
							t.Errorf("GET of an old page: %v %s", res, body)
						}
						page.wantRefused(t)
						wantPage(t, loadPageOf(t, there.Server, "/other", group).text, map[string]string{"g1": "note-next theme- text-", "g2": "note-next theme-old text-"}[group])
						next.wantOpen(t, "the next person")

						// The page took all away, or loaded again. From now on it is a page of the next person.
						wantIn(t, "a click over HTTP", page.post(t, "/other", "set", "text", "x"), "text-x")
						again := page.connect(t, "/other")
						again.do(t, "set", "note", "again")
						_ = again.ws.Close()
						page.connect(t, "/other").wantOpen(t, "the same page after a break")
					})
				}
			}
		}
	}
}

// markStore fails when core asks for the end of a session.
type markStore struct {
	SessionStore
	mark func(context.Context) error
}

func (s markStore) Get(ctx context.Context, session, page string) ([]byte, int64, error) {
	time.Sleep(2 * time.Millisecond) // so a page load saves its fields later than the page began
	if page == endPage {
		if err := s.mark(ctx); err != nil {
			return nil, 0, err
		}
	}
	return s.SessionStore.Get(ctx, session, page)
}

// The store fails, or does not answer. Then the page works on, and a click waits only a short time.
func TestEndSession_NoAnswerForAPage(t *testing.T) {
	for what, mark := range map[string]func(context.Context) error{
		"error":     func(context.Context) error { return errors.New("no store") },
		"no answer": func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() },
	} {
		t.Run(what, func(t *testing.T) {
			var asked atomic.Int32
			s := newEndServer(t, markStore{newTableStore(), func(ctx context.Context) error { asked.Add(1); return mark(ctx) }})
			page := loadPageOf(t, s.Server, "/", "g1")
			start := time.Now()
			wantIn(t, "a click over HTTP", page.post(t, "/", "set", "text", "x"), "text-x")
			name := page.token
			if took := time.Since(start); took > 2*maxMarkTime || asked.Load() != 1 {
				t.Errorf("the click took %s, and core asked %d times", took, asked.Load())
			}
			page.post(t, "/", "set", "text", "y")
			if asked.Load() != 2 || page.token != name {
				t.Error("after an error, core does not ask again")
			}
		})
	}
}

// A page asks one time if its session ended, and a later click over HTTP reads nothing more.
func TestEndSession_AsksOneTimeForAPage(t *testing.T) {
	var asked atomic.Int32
	s := newEndServer(t, markStore{newTableStore(), func(context.Context) error { asked.Add(1); return nil }})
	page := loadPageOf(t, s.Server, "/", "g1")
	for i := range 5 {
		text := fmt.Sprint("x", i)
		wantIn(t, "a click over HTTP", page.post(t, "/", "set", "text", text), "text-"+text)
	}
	if asked.Load() != 1 {
		t.Errorf("core asked %d times", asked.Load())
	}
	_, own := s.open(t, "/other")
	own.do(t, "signOut", "", nil)
	page.wantRefused(t)
}

// afterGet does something after core read a record.
type afterGet struct {
	SessionStore
	then func()
}

func (s afterGet) Get(ctx context.Context, session, page string) ([]byte, int64, error) {
	data, version, err := s.SessionStore.Get(ctx, session, page)
	s.then()
	return data, version, err
}

// slowSubscriber needs some time before it hears the other servers.
type slowSubscriber struct {
	*pubsub.RedisBroadcaster
	wait time.Duration
}

func (b slowSubscriber) SubscribeToGroupAction(groupID string) error {
	time.Sleep(b.wait)
	return b.RedisBroadcaster.SubscribeToGroupAction(groupID)
}

// countingSubscriber counts the subscriptions.
type countingSubscriber struct {
	*pubsub.RedisBroadcaster
	n *atomic.Int32
}

func (b countingSubscriber) SubscribeToGroupAction(groupID string) error {
	b.n.Add(1)
	return b.RedisBroadcaster.SubscribeToGroupAction(groupID)
}

// Each subscription is a call to Redis, so a request that gets no WebSocket makes none.
func TestRefusedSocketDoesNotSubscribe(t *testing.T) {
	_, s := endServers(t, true)
	var n atomic.Int32
	s.h.config.PubSubBroadcaster = countingSubscriber{s.h.config.PubSubBroadcaster.(*pubsub.RedisBroadcaster), &n}
	page := loadPageOf(t, s.Server, "/", "g1")
	res, body := page.do(t, http.MethodGet, "/", nil, http.Header{
		"Connection": {"Upgrade"}, "Upgrade": {"websocket"}, "Sec-Websocket-Version": {"13"}, "Sec-Websocket-Key": {"too short"}})
	if res.StatusCode != http.StatusBadRequest || n.Load() != 0 {
		t.Errorf("status %d %s with %d subscriptions", res.StatusCode, body, n.Load())
	}
	page.connect(t, "/")
	if n.Load() != 1 {
		t.Errorf("a WebSocket made %d subscriptions", n.Load())
	}
}

// The sign-out comes while a WebSocket opens: after core loaded the page, and before a sign-out
// can find the connection. A message of the other server that comes too early is lost.
func TestEndSession_WhileASocketOpens(t *testing.T) {
	for name, wait := range map[string]time.Duration{"1 server": 0, "2 servers": 0, "2 servers and a subscription of 10 ms": 10 * time.Millisecond, "2 servers and a subscription of 60 ms": 60 * time.Millisecond} {
		t.Run(name, func(t *testing.T) {
			here := newEndServer(t, nil)
			there := here
			if name != "1 server" {
				here, there = endServers(t, true)
				there.h.config.PubSubBroadcaster = slowSubscriber{there.h.config.PubSubBroadcaster.(*pubsub.RedisBroadcaster), wait}
			}
			var armed atomic.Bool
			signOut := func() {}
			there.h.config.SessionStore = afterGet{there.store, func() {
				if armed.CompareAndSwap(true, false) {
					signOut()
				}
			}}
			_, tb := here.open(t, "/") // so the second server hears nothing of the sign-out
			tb.do(t, "set", "note", "PRIVATE")
			page := loadPageOf(t, there.Server, "/", "g1") // younger than its stored fields
			_, other := here.open(t, "/other")
			signOut = func() { other.do(t, "signOut", "", nil) }
			armed.Store(true)
			// The message of the other server can come after the first tree, as for each open tab.
			ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(there.URL, "http")+"/?"+pageParam+"="+page.token, http.Header{"X-Group": {"g1"}})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = ws.Close() }()
			_ = ws.SetReadDeadline(time.Now().Add(3 * time.Second))
			for err == nil {
				_, _, err = ws.ReadMessage()
			}
			if !websocket.IsCloseError(err, WSCloseSessionEnded) {
				t.Errorf("the page of before stays open: %v", err)
			}
		})
	}
}

// The page that calls EndSession itself stays, and works on. Its answer has the new name, so the
// browser knows that the text of before must go.
func TestEndSession_OwnPageIsNotOld(t *testing.T) {
	withEachStore(t, func(t *testing.T, store SessionStore) {
		s := newEndServer(t, store)
		for _, over := range []string{"WebSocket", "HTTP", "redirect"} {
			t.Run(over, func(t *testing.T) {
				page, own := s.open(t, "/")
				before := page.token
				switch over {
				case "WebSocket":
					own.do(t, "signOut", "", nil)
				case "HTTP":
					page.post(t, "/", "signOut", "", "")
				case "redirect": // fetch follows it with the headers of the POST
					page.do(t, http.MethodPost, "/", strings.NewReader("lvt-action=signOut&how=own+page"), http.Header{
						"Content-Type": {"application/x-www-form-urlencoded"}, "Accept": {"application/json"}, pageHeader: {before}})
					_, body := page.do(t, http.MethodGet, "/", nil, http.Header{"Accept": {"application/json"}, pageHeader: {before}})
					page.renamed(body)
				}
				if was, is := stampOf(before), stampOf(page.token); is.at <= was.at || is.session != was.session {
					t.Errorf("the stamp was %v and is %v", was, is)
				}
				wantIn(t, "a click over HTTP", page.post(t, "/", "set", "text", "x"), "text-x")
				page.connect(t, "/").wantOpen(t, "the page of the sign-out")

				// Without a sign-out, a redirect to the own page keeps the stamp, and so its text.
				before = page.token
				_, body := page.do(t, http.MethodGet, "/", nil, http.Header{"Accept": {"application/json"}, pageHeader: {before}})
				if page.renamed(body); stampOf(page.token) != stampOf(before) {
					t.Errorf("the stamp of %s changes to %s", before, page.token)
				}
			})
		}
	})
}

// The network breaks while a form with a file is on its way. Then the session ends, and the
// rest of the file arrives.
func TestEndSession_BodyOnItsWay(t *testing.T) {
	for _, count := range []int{1, 2} {
		t.Run(fmt.Sprintf("%d servers", count), func(t *testing.T) {
			here := newEndFileServer(t, nil)
			there := here
			if count == 2 {
				here, there = endServers(t, true)
			}
			page, own := there.open(t, "/")
			text, contentType := fileForm("set", "PRIVATE.txt", 5)
			text = []byte(strings.Replace(string(text), "--"+boundaryOf(contentType), "--"+boundaryOf(contentType)+
				"\r\nContent-Disposition: form-data; name=\"note\"\r\n\r\nPRIVATE\r\n--"+boundaryOf(contentType), 1))
			body, w := io.Pipe()
			done := make(chan answered, 1)
			go func() { done <- page.sendFile(context.Background(), body, contentType, 5) }()
			_, _ = w.Write(text[:len(text)-20])
			conn := there.h.registry.GetByGroup("g1")[0]
			time.Sleep(50 * time.Millisecond) // the request found its WebSocket
			_ = own.ws.Close()
			receive(t, "the end of the connection", conn.Left())
			_, other := here.open(t, "/other")
			other.do(t, "signOut", "", nil)
			_, next := there.open(t, "/")
			next.do(t, "set", "theme", "next")
			_, _ = w.Write(text[len(text)-20:])
			_ = w.Close()
			if got := receive(t, "the answer", done); got.status != http.StatusGone || got.header.Get(endedHeader) == "" {
				t.Errorf("the form of the old page: %d %s", got.status, got.body)
			}
			there.wantNothingPrivate(t, "/")
			wantPage(t, there.load(t, "/"), "note- theme-next text-")
		})
	}
}

func boundaryOf(contentType string) string {
	_, b, _ := strings.Cut(contentType, "boundary=")
	return b
}

// The page calls EndSession while it has uploads. The next person of this page sees no file of
// before, and core keeps no part of one. A complete file in the folder of the app stays there.
func TestEndSession_UploadsOfTheOwnPage(t *testing.T) {
	for _, over := range []string{"WebSocket", "form"} {
		t.Run(over, func(t *testing.T) {
			t.Chdir(t.TempDir()) // for .uploads
			s := newEndServer(t, nil, WithUpload("doc", UploadConfig{MaxFileSize: 1000}), WithUpload("kept", UploadConfig{Dir: "kept", MaxFileSize: 1000}))
			page, own := s.open(t, "/")
			start := func(field, name string, parts int) {
				t.Helper()
				_ = own.ws.WriteJSON(map[string]any{"action": "upload_start", "upload_name": field, "files": []any{map[string]any{"name": name, "type": "text/plain", "size": 10}}})
				var id string
				for id == "" {
					entries, _ := own.next(t, "the entry")["entries"].([]any)
					if len(entries) > 0 {
						id, _ = entries[0].(map[string]any)["entry_id"].(string)
					}
				}
				for i := range parts {
					_ = own.ws.WriteJSON(map[string]any{"action": "upload_chunk", "entry_id": id, "offset": 5 * i, "total": 10, "chunk_base64": base64.StdEncoding.EncodeToString([]byte("12345"))})
				}
				if parts == 2 {
					_ = own.ws.WriteJSON(map[string]any{"action": "upload_complete", "upload_name": field, "entry_ids": []string{id}})
				}
			}
			start("doc", "PRIVATE-part.txt", 1)
			start("kept", "PRIVATE-kept.txt", 2)
			own.until(t, "upload_kept_complete")
			files := func() (all []string) {
				_ = filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
					if err == nil && !d.IsDir() {
						all = append(all, path)
					}
					return nil
				})
				return all
			}
			if got := files(); len(got) != 2 {
				t.Fatalf("before the sign-out: %v", got)
			}
			if over == "form" {
				own.brought(t, "the form", page.sendForm(t, 5, "signOut", "how", "no cookie"))
			} else {
				own.do(t, "signOut", "", nil)
			}
			own.do(t, "set", "text", "next")
			for name, u := range s.h.registry.GetByGroup("g1")[0].Uploads.(*upload.Registry).GetAllUploads() {
				if got := u.GetEntries(); len(got) != 0 {
					t.Errorf("%s still has %d files", name, len(got))
				}
			}
			if got := files(); len(got) != 1 || !strings.HasPrefix(got[0], "kept") {
				t.Errorf("after the sign-out: %v", got)
			}
		})
	}
}

// The browser got an address for a file, and says that the upload is complete only after the
// sign-out. A client that sends no name of its page gets no file either.
func TestEndSession_AddressOfBefore(t *testing.T) {
	for _, count := range []int{1, 2} {
		for _, how := range []string{"sign-out", "no answer for the mark", "nothing"} {
			if count == 2 && how == "no answer for the mark" {
				continue // the same as with one server
			}
			t.Run(fmt.Sprintf("%d servers/%s", count, how), func(t *testing.T) {
				ends := how != "nothing"
				var store SessionStore
				if how == "no answer for the mark" {
					store = markStore{newTableStore(), func(context.Context) error { return errors.New("no store") }}
				}
				here := newEndServer(t, store)
				there := here
				if count == 2 {
					here, there = endServers(t, false)
				}
				page, _ := there.open(t, "/")
				send := func(phase, body string) string {
					t.Helper()
					_, answer := page.do(t, http.MethodPost, "/", strings.NewReader(body), http.Header{
						"Content-Type": {"application/json"}, "Accept": {"application/json"}, "X-Lvt-Upload": {phase}})
					return answer
				}
				found := regexp.MustCompile(`https://[^"]*`).FindString(send("start", `{"action":"upload_start","upload_name":"direct","files":[{"name":"PRIVATE.txt","type":"text/plain","size":10}]}`))
				if found == "" {
					t.Fatal("no address")
				}
				address, _ := strconv.Unquote(`"` + found + `"`)
				if how == "sign-out" {
					_, own := here.open(t, "/other")
					own.do(t, "signOut", "", nil)
				}
				done, _ := json.Marshal(map[string]any{"action": "upload_complete", "upload_name": "direct",
					"entries": []any{map[string]any{"ref": address, "client_name": "PRIVATE.txt", "client_type": "text/plain", "client_size": 10}}})
				answer := send("complete", string(done))
				if got := there.load(t, "/"); strings.Contains(got, "PRIVATE") == ends {
					t.Errorf("the page has %s after %s", got, answer)
				}
			})
		}
	}
}
