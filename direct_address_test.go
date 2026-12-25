package livetemplate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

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
	direct := UploadConfig{Mode: UploadModeDirect, External: uniqueAddress{}, MaxFileSize: 100}
	opts = append([]Option{
		WithUpload("doc", direct), WithUpload("photo", direct),
		WithUpload("scan", UploadConfig{MaxFileSize: 100}), WithUpload("pass", UploadConfig{Mode: UploadModeProxied}),
		WithParseText(`<p>{{.Got}}</p><i>{{.lvt.Error "doc"}}</i><b>{{.lvt.UploadError "doc"}}</b><ul>{{range .lvt.Uploads "doc"}}<li>{{.ExternalRef}}</li>{{end}}</ul>`),
	}, opts...)
	srv := httptest.NewServer(Must(New("address", opts...)).Handle(addressController{}, AsState(&addressState{})))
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

// A different name or size is a different file. The type is the one of the start.
func TestDirectUploadKeepsItsFile(t *testing.T) {
	url := addressServer(t).URL
	p := newPerson(t, url)
	address := p.docAddress(url)
	for file, accepted := range map[string]bool{
		`"client_name":"a.txt","type":"image/png","size":5`: true,
		`"client_name":"../x.exe","type":"","size":5`:       false,
		`"client_name":"a.txt","type":"","size":99`:         false,
	} {
		answer := p.post(url, "complete", fmt.Sprintf(`{"action":"upload_complete","upload_name":"doc","entries":[{%s,"ref":%q}]}`, file, address))
		if accepted {
			wantAccepted(t, answer, address)
		} else {
			wantRefused(t, answer, address)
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
			if got := strings.Join(kept.List(t.Context()), " "); strings.Contains(got, directPrefix) {
				t.Errorf("List gives the addresses as sessions: %s", got)
			}

			logged := captureLog(t)
			alone := addressServer(t).URL
			wantRefused(t, p.complete(alone, "doc", address), address)
			if !strings.Contains(logged(), "SessionStore") {
				t.Errorf("the log does not name the SessionStore: %s", logged())
			}
		})
	}
}

func captureLog(t *testing.T) func() string {
	t.Helper()
	var mu sync.Mutex
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(lockedWriter{&mu, &buf}, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	return func() string { mu.Lock(); defer mu.Unlock(); return buf.String() }
}

type lockedWriter struct {
	mu *sync.Mutex
	w  io.Writer
}

func (l lockedWriter) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(b)
}

// badStore is a store that cannot keep the addresses.
type badStore struct {
	SessionStore
	get func(any) any
	set error
}

func (s badStore) Get(ctx context.Context, id string) any { return s.get(s.SessionStore.Get(ctx, id)) }
func (s badStore) Set(ctx context.Context, id string, v any) error {
	if s.set != nil {
		return s.set
	}
	return s.SessionStore.Set(ctx, id, v)
}

func TestDirectUploadNeedsAStoreThatKeepsIt(t *testing.T) {
	same := func(v any) any { return v }
	for name, bad := range map[string]badStore{
		"refuses": {set: errors.New("disk full"), get: same},
		"forgets": {get: func(any) any { return nil }},
		"changes": {get: func(v any) any {
			if b, ok := v.([]byte); ok {
				return string(b)
			}
			return v
		}},
	} {
		t.Run(name, func(t *testing.T) {
			memory := NewMemorySessionStore()
			t.Cleanup(memory.Close)
			bad.SessionStore = memory
			logged := captureLog(t)
			url := addressServer(t, WithSessionStore(bad)).URL
			p := newPerson(t, url)
			e := p.start(url, "a.txt")[0]
			if e.Valid || e.External != nil || e.Error == "" {
				t.Errorf("the browser got an address that the server cannot check later: %+v", e)
			}
			if strings.Contains(e.Error, "disk full") {
				t.Errorf("the browser got the error of the store: %s", e.Error)
			}
			if !strings.Contains(logged(), "SessionStore") {
				t.Errorf("the log does not name the SessionStore: %s", logged())
			}

			// Over a WebSocket the connection knows the address, so the upload works.
			u := connectUploader(t, "ws"+strings.TrimPrefix(url, "http")+"/", "")
			u.send(map[string]any{"action": "upload_start", "upload_name": "doc", "files": []any{map[string]any{"name": "a.txt", "type": "text/plain", "size": 5}}})
			if b := u.wait(`"entries"`); !bytes.Contains(b, []byte(`"valid":true`)) {
				t.Errorf("no upload over the WebSocket: %s", b)
			}
		})
	}
}

// The client chooses between the WebSocket and HTTP again when the file arrived.
func TestDirectUploadOutlivesItsSocket(t *testing.T) {
	srv := addressServer(t, WithAuthenticator(&fixedGroupAuth{groupID: t.Name()}))
	u := connectUploader(t, "ws"+strings.TrimPrefix(srv.URL, "http")+"/", "")
	u.send(map[string]any{"action": "upload_start", "upload_name": "doc", "files": []any{map[string]any{"name": "a.txt", "type": "application/octet-stream", "size": 5}}})
	var reply struct {
		Entries []givenFile `json:"entries"`
	}
	if err := json.Unmarshal(u.wait(`"entries"`), &reply); err != nil {
		t.Fatal(err)
	}
	_ = u.ws.Close()
	address := reply.Entries[0].External.URL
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
