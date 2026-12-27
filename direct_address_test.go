package livetemplate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

type addressState struct {
	Got string `lvt:"persist"`
	N   int    `lvt:"persist"`
}

// addressController shows the files that each completion got.
type addressController struct{}

func (addressController) show(s addressState, ctx *Context, field string) (addressState, error) {
	s.N++ // so that each answer has Got
	files := ctx.GetCompletedUploads(field)
	s.Got = fmt.Sprintf("%d %d files", s.N, len(files))
	for _, e := range files {
		s.Got += fmt.Sprintf(" [%s %s %s %d %s]", field, e.ClientName, e.ClientType, e.ClientSize, e.ExternalRef)
	}
	return s, nil
}

func (c addressController) UploadDocComplete(s addressState, ctx *Context) (addressState, error) {
	return c.show(s, ctx, "doc")
}

func (c addressController) UploadPhotoComplete(s addressState, ctx *Context) (addressState, error) {
	return c.show(s, ctx, "photo")
}

func (c addressController) UploadScanComplete(s addressState, ctx *Context) (addressState, error) {
	return c.show(s, ctx, "scan")
}

func (c addressController) UploadPassComplete(s addressState, ctx *Context) (addressState, error) {
	return c.show(s, ctx, "pass")
}

func (addressController) OnUpload(*UploadPart, *Context) error { return nil }

// uniqueAddress gives each file its own address, as a real store does.
type uniqueAddress struct{}

func (uniqueAddress) Presign(e *UploadEntry) (UploadMeta, error) {
	return UploadMeta{Uploader: "s3", URL: "https://bucket.example/" + e.ID + "/a%20b?X-Sig=1&X-Exp=2"}, nil
}

func addressServer(t *testing.T, opts ...Option) *httptest.Server {
	t.Helper()
	return namedAddressServer(t, "address", opts...)
}

func namedAddressServer(t *testing.T, name string, opts ...Option) *httptest.Server {
	t.Helper()
	direct := UploadConfig{Mode: UploadModeDirect, External: uniqueAddress{}, MaxFileSize: 100}
	opts = append([]Option{
		WithUpload("doc", direct), WithUpload("photo", direct),
		WithUpload("scan", UploadConfig{MaxFileSize: 100}), WithUpload("pass", UploadConfig{Mode: UploadModeProxied}),
		WithParseText(`<p>{{.Got}}</p><i>{{.lvt.Error "doc"}}</i><b>{{.lvt.UploadError "doc"}}</b><ul>{{range .lvt.Uploads "doc"}}<li>{{.ExternalRef}}</li>{{end}}</ul>`),
	}, opts...)
	srv := httptest.NewServer(Must(New(name, opts...)).Handle(addressController{}, AsState(&addressState{})))
	t.Cleanup(srv.Close)
	return srv
}

// person is one browser: it keeps its cookies.
type person struct {
	*testing.T
	cookies []*http.Cookie
}

func newPerson(t *testing.T, url string) *person {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return &person{t, resp.Cookies()}
}

func (p *person) post(url, phase, body string) string {
	p.Helper()
	resp := postUpload(p.T, url, phase, body, p.cookies)
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		p.Fatal(err)
	}
	return string(b)
}

type givenFile struct {
	Valid    bool   `json:"valid"`
	Error    string `json:"error"`
	External *struct {
		URL string `json:"url"`
	} `json:"external"`
}

func (p *person) start(url string, names ...string) []givenFile {
	p.Helper()
	files := make([]string, len(names))
	for i, name := range names {
		files[i] = fmt.Sprintf(`{"name":%q,"type":"application/octet-stream","size":5}`, name)
	}
	var reply struct {
		Entries []givenFile `json:"entries"`
	}
	body := p.post(url, "start", `{"action":"upload_start","upload_name":"doc","files":[`+strings.Join(files, ",")+`]}`)
	if err := json.Unmarshal([]byte(body), &reply); err != nil || len(reply.Entries) != len(names) {
		p.Fatalf("start: %v: %.300s", err, body)
	}
	return reply.Entries
}

func (p *person) docAddress(url string) string {
	p.Helper()
	e := p.start(url, "a.txt")[0]
	if !e.Valid || e.External == nil {
		p.Fatalf("no address: %+v", e)
	}
	return e.External.URL
}

// complete sends what the client sends. The client leaves out a type that the
// browser does not know.
func (p *person) complete(url, field, address string) string {
	p.Helper()
	return p.post(url, "complete", fmt.Sprintf(`{"action":"upload_complete","upload_name":%q,"entries":[{"client_name":"a.txt","type":"","size":5,"ref":%q}]}`, field, address))
}

const refusedAddress = "the upload is not known or too old"

// plain is an answer as the browser shows it.
func plain(answer string) string {
	return html.UnescapeString(strings.NewReplacer(`\u0026`, "&", `\u003c`, "<", `\u003e`, ">").Replace(answer))
}

func wantAccepted(t *testing.T, answer, address string) {
	t.Helper()
	if !strings.Contains(plain(answer), "[doc a.txt application/octet-stream 5 "+address+"]") {
		t.Errorf("the action did not get %s: %s", address, answer)
	}
}

func wantRefused(t *testing.T, answer, address string) {
	t.Helper()
	if strings.Contains(plain(answer), address) {
		t.Errorf("the action got %s: %s", address, answer)
	}
	if !strings.Contains(answer, `"success":false`) || !strings.Contains(answer, refusedAddress) {
		t.Errorf("no error for %s: %s", address, answer)
	}
}

func TestDirectAddressMustBeGiven(t *testing.T) {
	for _, opts := range [][]Option{nil, {WithWebSocketDisabled()}} {
		t.Run(fmt.Sprintf("options=%d", len(opts)), func(t *testing.T) {
			url := addressServer(t, opts...).URL
			p := newPerson(t, url)
			for _, field := range []string{"doc", "scan", "pass"} {
				wantRefusedField(t, p.complete(url, field, "https://evil.example/x"))
			}
			answer := p.complete(url, "doc", "http://169.254.0.1/secret")
			wantRefused(t, answer, "169.254.0.1")
			if n := strings.Count(answer, refusedAddress); n != 3 { // meta, .lvt.Error and .lvt.UploadError
				t.Errorf("the error is in %d places, want 3: %s", n, answer)
			}

			address := p.docAddress(url)
			wantRefused(t, p.complete(url, "photo", address), address)
			wantRefused(t, newPerson(t, url).complete(url, "doc", address), address)
			for _, other := range []string{address + "#", strings.Replace(address, "bucket", "BUCKET", 1), strings.Replace(address, "%20", " ", 1), address + "&x=1"} {
				wantRefusedField(t, p.complete(url, "doc", other))
			}
			wantAccepted(t, p.complete(url, "doc", address), address)
			wantAccepted(t, p.complete(url, "doc", address), address) // the browser got no answer to the first one
		})
	}
}

func wantRefusedField(t *testing.T, answer string) {
	t.Helper()
	if !strings.Contains(answer, `"success":false`) || strings.Contains(answer, "https://") {
		t.Errorf("not refused: %s", answer)
	}
}

// A different name is a different file. The type is the one of the start. The size is
// what the browser says, at the start and at the end.
func TestDirectUploadKeepsItsFile(t *testing.T) {
	url := addressServer(t).URL
	p := newPerson(t, url)
	address := p.docAddress(url)
	for file, want := range map[string]string{
		`"client_name":"a.txt","type":"image/png","size":5`: "1 files [doc a.txt application/octet-stream 5 " + address + "]",
		`"client_name":"../x.exe","type":"","size":5`:       refusedAddress,
		`"client_name":"a.txt","type":"","size":101`:        "exceeds maximum 100 bytes",
	} {
		answer := plain(p.post(url, "complete", fmt.Sprintf(`{"action":"upload_complete","upload_name":"doc","entries":[{%s,"ref":%q}]}`, file, address)))
		if !strings.Contains(answer, want) || strings.Contains(want, "1 files") != strings.Contains(answer, `"success":true`) {
			t.Errorf("%s: want %s: %s", file, want, answer)
		}
	}
}

func TestDirectAddressOnOtherServer(t *testing.T) {
	redisStore := func(t *testing.T) SessionStore {
		s := NewRedisSessionStore(redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()}))
		t.Cleanup(func() { _ = s.Close() })
		return s
	}
	memory := func(t *testing.T) SessionStore {
		s := NewMemorySessionStore()
		t.Cleanup(s.Close)
		return s
	}
	for name, store := range map[string]func(*testing.T) SessionStore{"memory": memory, "redis": redisStore} {
		t.Run(name, func(t *testing.T) {
			kept := store(t)
			shared := WithSessionStore(kept)
			first, second := addressServer(t, shared).URL, addressServer(t, shared).URL
			p := newPerson(t, first)
			address := p.docAddress(first)
			wantAccepted(t, p.complete(second, "doc", address), address)
			if got, err := kept.List(t.Context()); err != nil || strings.Contains(strings.Join(got, " "), directPrefix) {
				t.Errorf("List gives the addresses as sessions: %s, %v", got, err)
			}

			logged := captureSlog(t)
			alone := addressServer(t).URL
			wantRefused(t, p.complete(alone, "doc", address), address)
			if !strings.Contains(logged.String(), "must share one SessionStore") {
				t.Errorf("the log does not name the SessionStore: %s", logged.String())
			}
		})
	}
}

// Two handlers can share a store and a session. Each has its own guard and its own
// storage, so an address of one page is no use on another page.
func TestDirectAddressStaysOnItsPage(t *testing.T) {
	memory := NewMemorySessionStore()
	t.Cleanup(memory.Close)
	handler := func(t *testing.T) http.Handler {
		return addressServer(t, WithSessionStore(memory)).Config.Handler
	}
	one := handler(t)
	for name, pages := range map[string]map[string]http.Handler{
		"two handlers": {"/pub/": handler(t), "/adm/": handler(t)},
		"one handler":  {"/pub/": one, "/adm/": one},
		"same prefix":  {"/pub/": http.StripPrefix("/pub", handler(t)), "/adm/": http.StripPrefix("/adm", handler(t))},
	} {
		t.Run(name, func(t *testing.T) {
			mux := http.NewServeMux()
			for path, page := range pages {
				mux.Handle(path, page)
			}
			first, second := httptest.NewServer(mux), httptest.NewServer(mux)
			t.Cleanup(first.Close)
			t.Cleanup(second.Close)
			p := newPerson(t, first.URL+"/pub/")
			address := p.docAddress(first.URL + "/pub")
			wantRefused(t, p.complete(first.URL+"/adm", "doc", address), address)
			wantAccepted(t, p.complete(second.URL+"/pub", "doc", address), address)
			wantAccepted(t, p.complete(second.URL+"/pub/?tab=2&x=", "doc", address), address)
		})
	}
}

// Two hosts can have different handlers at one path.
func TestDirectAddressStaysAtItsTemplate(t *testing.T) {
	memory := NewMemorySessionStore()
	t.Cleanup(memory.Close)
	shared := WithSessionStore(memory)
	public, admin := namedAddressServer(t, "public", shared).URL, namedAddressServer(t, "admin", shared).URL
	p := newPerson(t, public)
	address := p.docAddress(public)
	wantRefused(t, p.complete(admin, "doc", address), address)
	wantAccepted(t, p.complete(public, "doc", address), address)
}

// A presigner can change the entry, for example to use its own id.
func TestPresignerCanChangeItsEntry(t *testing.T) {
	for name, change := range map[string]func(*UploadEntry){
		"id":       func(e *UploadEntry) { e.ID = "db-17" },
		"empty id": func(e *UploadEntry) { e.ID = "" },
		"name":     func(e *UploadEntry) { e.ClientName = "clean.txt" },
		"size":     func(e *UploadEntry) { e.ClientSize = 6 },
	} {
		t.Run(name, func(t *testing.T) {
			given := 0
			srv := addressServer(t, WithUpload("doc", UploadConfig{Mode: UploadModeDirect, External: presignFunc(func(e *UploadEntry) (UploadMeta, error) {
				change(e)
				given++
				return UploadMeta{URL: fmt.Sprintf("https://bucket.example/%d", given)}, nil
			})}))
			p := newPerson(t, srv.URL)
			for _, e := range p.start(srv.URL, "a.txt", "a.txt") {
				if e.External == nil {
					t.Fatalf("no address: %+v", e)
				}
				wantAccepted(t, p.complete(srv.URL, "doc", e.External.URL), e.External.URL)
			}

			u := connectUploader(t, "ws"+strings.TrimPrefix(srv.URL, "http")+"/", "")
			if e := u.startDoc(); !e.Valid {
				t.Errorf("the start over a WebSocket: %+v", e)
			}
			u.send(map[string]any{"action": actionPing})
			u.wait("pong")
		})
	}
}

// startDoc starts one file over the WebSocket.
func (u *uploader) startDoc() givenFile {
	u.Helper()
	u.send(map[string]any{"action": "upload_start", "upload_name": "doc", "files": []any{map[string]any{"name": "a.txt", "type": "application/octet-stream", "size": 5}}})
	var reply struct {
		Entries []givenFile `json:"entries"`
	}
	if err := json.Unmarshal(u.wait(`"entries"`), &reply); err != nil {
		u.Fatal(err)
	}
	return reply.Entries[0]
}

// The client keeps one file for each name. For two files with one name it sends the size
// of the last one two times.
func TestDirectUploadsWithOneName(t *testing.T) {
	url := addressServer(t).URL
	p := newPerson(t, url)
	var reply struct {
		Entries []givenFile `json:"entries"`
	}
	body := p.post(url, "start", `{"action":"upload_start","upload_name":"doc","files":[{"name":"a.txt","type":"","size":5},{"name":"a.txt","type":"","size":9}]}`)
	if err := json.Unmarshal([]byte(body), &reply); err != nil || len(reply.Entries) != 2 {
		t.Fatalf("start: %v: %s", err, body)
	}
	for _, e := range reply.Entries {
		answer := p.post(url, "complete", fmt.Sprintf(`{"action":"upload_complete","upload_name":"doc","entries":[{"client_name":"a.txt","type":"","size":9,"ref":%q}]}`, e.External.URL))
		if !strings.Contains(plain(answer), "1 files [doc a.txt  9 "+e.External.URL+"]") {
			t.Errorf("the action did not get %s: %s", e.External.URL, answer)
		}
	}
}

// slowStore keeps the addresses after open is closed.
type slowStore struct {
	SessionStore
	open chan struct{}
	kept chan struct{} // one value for each address or list
}

func (s slowStore) Set(ctx context.Context, session, page string, data []byte, old, new int64) (bool, error) {
	if !strings.HasPrefix(session, "lvt-direct-uploads:") {
		return s.SessionStore.Set(ctx, session, page, data, old, new)
	}
	<-s.open
	if err := ctx.Err(); err != nil {
		return false, err
	}
	defer func() { s.kept <- struct{}{} }()
	return s.SessionStore.Set(ctx, session, page, data, old, new)
}

// The connection knows its addresses, so nobody on it waits for the store.
func TestSocketDoesNotWaitForTheStore(t *testing.T) {
	memory := NewMemorySessionStore()
	t.Cleanup(memory.Close)
	store := slowStore{memory, make(chan struct{}), make(chan struct{}, 10)}
	srv := addressServer(t, WithSessionStore(store), WithAuthenticator(&fixedGroupAuth{groupID: t.Name()}))
	open := sync.OnceFunc(func() { close(store.open) })
	t.Cleanup(open)

	u := connectUploader(t, "ws"+strings.TrimPrefix(srv.URL, "http")+"/", "")
	e := u.startDoc()
	u.send(map[string]any{"action": actionPing})
	u.wait("pong")
	_ = u.ws.Close()

	// The client can end this upload on the next server, so this one waits for the store.
	stopped := make(chan error, 1)
	go func() { stopped <- srv.Config.Handler.(LiveHandler).Shutdown(context.WithoutCancel(t.Context())) }()
	select {
	case <-stopped:
		t.Fatal("the server stopped before the store had the address")
	case <-time.After(200 * time.Millisecond):
	}
	open()
	if err := <-stopped; err != nil {
		t.Error(err)
	}
	wantAccepted(t, (&person{T: t}).complete(addressServer(t, WithSessionStore(memory), WithAuthenticator(&fixedGroupAuth{groupID: t.Name()})).URL, "doc", e.External.URL), e.External.URL)
}

// panicStore is a store of an app that has an error of its own.
type panicStore struct{ SessionStore }

func (s panicStore) Set(ctx context.Context, session, page string, data []byte, old, new int64) (bool, error) {
	if strings.HasPrefix(session, directPrefix) {
		panic("no connection")
	}
	return s.SessionStore.Set(ctx, session, page, data, old, new)
}

func TestPanicInTheStoreDoesNotStopTheServer(t *testing.T) {
	memory := NewMemorySessionStore()
	t.Cleanup(memory.Close)
	logged := captureSlog(t)
	srv := addressServer(t, WithSessionStore(panicStore{memory}))
	u := connectUploader(t, "ws"+strings.TrimPrefix(srv.URL, "http")+"/", "")
	if e := u.startDoc(); !e.Valid {
		t.Errorf("the start over a WebSocket: %+v", e)
	}
	waitForLog(t, logged, "no connection")
}

// staleStore is a replica: its reads do not have the last writes yet.
type staleStore struct {
	SessionStore
	behind *atomic.Bool
}

func (s staleStore) Get(ctx context.Context, session, page string) ([]byte, int64, error) {
	if s.behind.Load() {
		return nil, 0, nil
	}
	return s.SessionStore.Get(ctx, session, page)
}

func TestDirectUploadWithAStoreThatIsBehind(t *testing.T) {
	memory := NewMemorySessionStore()
	t.Cleanup(memory.Close)
	store := staleStore{memory, &atomic.Bool{}}
	url := addressServer(t, WithSessionStore(store)).URL
	p := newPerson(t, url)
	store.behind.Store(true)
	address := p.docAddress(url)
	store.behind.Store(false)
	wantAccepted(t, p.complete(url, "doc", address), address)
}

// badStore is a store that cannot keep the addresses.
type badStore struct {
	SessionStore
	get func([]byte) []byte
	set error
}

func (s badStore) Get(ctx context.Context, session, page string) ([]byte, int64, error) {
	data, version, err := s.SessionStore.Get(ctx, session, page)
	if data = s.get(data); data == nil {
		version = 0
	}
	return data, version, err
}

func (s badStore) Set(ctx context.Context, session, page string, data []byte, old, new int64) (bool, error) {
	if s.set != nil {
		return false, s.set
	}
	return s.SessionStore.Set(ctx, session, page, data, old, new)
}

func TestDirectUploadNeedsAStoreThatKeepsIt(t *testing.T) {
	same := func(data []byte) []byte { return data }
	for name, bad := range map[string]badStore{
		"refuses": {set: errors.New("disk full"), get: same},
		"forgets": {get: func([]byte) []byte { return nil }},
		"changes": {get: scramble},
	} {
		t.Run(name, func(t *testing.T) {
			memory := NewMemorySessionStore()
			t.Cleanup(memory.Close)
			bad.SessionStore = memory
			logged := captureSlog(t)
			url := addressServer(t, WithSessionStore(bad)).URL
			p := newPerson(t, url)
			if name == "forgets" { // like a replica that is behind, so only the end can tell
				address := p.docAddress(url)
				wantRefused(t, p.complete(url, "doc", address), address)
				waitForLog(t, logged, "must share one SessionStore")
			} else {
				e := p.start(url, "a.txt")[0]
				if e.Valid || e.External != nil || e.Error == "" {
					t.Errorf("the browser got an address that the server cannot check later: %+v", e)
				}
				if strings.Contains(e.Error, "disk full") {
					t.Errorf("the browser got the error of the store: %s", e.Error)
				}
				waitForLog(t, logged, directStoreFailed)
			}

			// Over a WebSocket the connection knows the address, so the upload works.
			u := connectUploader(t, "ws"+strings.TrimPrefix(url, "http")+"/", "")
			if e := u.startDoc(); !e.Valid {
				t.Errorf("no upload over the WebSocket: %+v", e)
			}
		})
	}
}

// The client chooses between the WebSocket and HTTP again when the file arrived.
func TestDirectUploadOutlivesItsSocket(t *testing.T) {
	memory := NewMemorySessionStore()
	t.Cleanup(memory.Close)
	store := slowStore{memory, make(chan struct{}), make(chan struct{}, 10)}
	close(store.open)
	srv := addressServer(t, WithSessionStore(store), WithAuthenticator(&fixedGroupAuth{groupID: t.Name()}))
	u := connectUploader(t, "ws"+strings.TrimPrefix(srv.URL, "http")+"/", "")
	address := u.startDoc().External.URL
	_ = u.ws.Close()
	<-store.kept
	wantAccepted(t, (&person{T: t}).complete(srv.URL, "doc", address), address)
}

// Two tabs upload at the same moment, and no address gets lost.
func TestDirectUploadsAtTheSameMoment(t *testing.T) {
	memory := NewMemorySessionStore()
	t.Cleanup(memory.Close)
	servers := []string{addressServer(t, WithSessionStore(memory)).URL, addressServer(t, WithSessionStore(memory)).URL}
	p := newPerson(t, servers[0])
	addresses := make([]string, 40)
	var wg sync.WaitGroup
	for i := range addresses {
		wg.Go(func() { addresses[i] = p.docAddress(servers[i%2]) })
	}
	wg.Wait()
	for _, address := range addresses {
		wantAccepted(t, p.complete(servers[0], "doc", address), address)
	}
}
