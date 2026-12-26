package livetemplate

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/livetemplate/livetemplate/internal/upload"
)

// startPage has one upload field for each mode.
type startPage struct {
	url       string
	refusal   atomic.Pointer[error] // of the action guard
	mu        sync.Mutex
	addressed []string // the files for which the storage gave an address
}

func (p *startPage) Presign(e *UploadEntry) (UploadMeta, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.addressed = append(p.addressed, e.ClientName)
	return UploadMeta{Uploader: "s3", URL: "https://bucket.example/" + e.ID}, nil
}

func (p *startPage) takeAddressed() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	files := p.addressed
	p.addressed = nil
	return files
}

func newStartPage(t *testing.T, opts ...Option) *startPage {
	t.Helper()
	p := &startPage{}
	opts = append([]Option{
		WithUpload("volume", UploadConfig{Dir: t.TempDir()}),
		WithUpload("direct", UploadConfig{Mode: UploadModeDirect, External: p}),
		WithUpload("proxied", UploadConfig{Mode: UploadModeProxied}),
		WithUpload("preview", UploadConfig{Mode: UploadModePreview}),
		WithParseText(`<p>{{.Got}}</p>`),
	}, opts...)
	srv := httptest.NewServer(Must(New("start", opts...)).Handle(addressController{}, AsState(&addressState{}), WithActionGuard(func(*Context) error {
		if err := p.refusal.Load(); err != nil {
			return *err
		}
		return nil
	})))
	t.Cleanup(srv.Close)
	p.url = srv.URL
	return p
}

// askOverWebSocket opens a WebSocket. The result sends a message and returns the next
// message of the server.
func askOverWebSocket(t *testing.T, url string) func(message string) string {
	t.Helper()
	ws := connectWS(t, "ws"+strings.TrimPrefix(url, "http"))
	frames := wsFrameReader(t, ws)
	return func(message string) string {
		t.Helper()
		sendText(t, ws, message)
		return waitFrame(t, frames)
	}
}

func startAnswer(t *testing.T, message string) (answer upload.UploadStartResponse) {
	t.Helper()
	if err := json.Unmarshal([]byte(message), &answer); err != nil || len(answer.Entries) == 0 {
		t.Fatalf("no answer to upload_start: %v: %.300s", err, message)
	}
	return answer
}

// The client waits for an answer to each upload_start, and it takes the next answer to a
// field for the oldest start of this field.
func TestEachUploadStartGetsAnAnswer(t *testing.T) {
	const good = `{"action":"upload_start","upload_name":"direct","files":[{"name":"a.txt","type":"text/plain","size":5}]}`
	for name, tc := range map[string]struct {
		message, field, file, reason string
		guard                        error
		overHTTP                     int
	}{
		"the guard refuses": {
			strings.Replace(good, `}]`, `},{"name":"b.txt","type":"text/plain","size":5}]`, 1),
			"direct", "a.txt", "no right", errors.New("no right"), 200},
		"the guard does not find the page": {good, "direct", "a.txt", ErrNotFound.Error(), ErrNotFound, 404},
		"a field that is not declared":     {strings.Replace(good, "direct", "nosuch", 1), "nosuch", "a.txt", `nosuch: upload "nosuch" not configured`, nil, 200},
		"a size that is a text":            {strings.Replace(good, "5", `"5"`, 1), "direct", "a.txt", cannotTakeUpload, nil, 200},
		"a negative size":                  {strings.Replace(good, "5", "-5", 1), "direct", "a.txt", cannotTakeUpload, nil, 200},
		"a message that is cut off":        {strings.TrimSuffix(good, `ize":5}]}`), "direct", "a.txt", cannotTakeUpload, nil, 200},
		"no files":                         {`{"action":"upload_start","upload_name":"direct","files":[]}`, "direct", "", cannotTakeUpload, nil, 200},
	} {
		t.Run(name, func(t *testing.T) {
			page := newStartPage(t)
			check := func(transport, message string) {
				t.Helper()
				answer := startAnswer(t, message)
				e := answer.Entries[0]
				if answer.UploadName != tc.field || len(answer.Entries) != 1 || e.EntryID == "" || e.ClientName != tc.file || e.Valid || e.Error != tc.reason {
					t.Errorf("%s: got %s, want one refused entry with the file %q and %q", transport, message, tc.file, tc.reason)
				}
			}

			ask := askOverWebSocket(t, page.url)
			if tc.guard != nil {
				page.refusal.Store(&tc.guard)
			}
			check("WebSocket", ask(tc.message))
			p := newPerson(t, page.url)
			resp := postUpload(t, page.url, "start", tc.message, p.cookies)
			_ = resp.Body.Close()
			if resp.StatusCode != tc.overHTTP {
				t.Fatalf("status %d, want %d", resp.StatusCode, tc.overHTTP)
			}
			if tc.overHTTP == http.StatusOK {
				check("HTTP", p.post(page.url, "start", tc.message))
			}
			if files := page.takeAddressed(); len(files) != 0 {
				t.Errorf("the storage gave an address for %q", files)
			}

			page.refusal.Store(nil)
			if next := startAnswer(t, ask(good)); !next.Entries[0].Valid {
				t.Errorf("the next start got %+v, want one answer for each start", next)
			}
		})
	}
}

// Without the name of a field there is no answer that the client can use.
func TestUploadStartWithoutField(t *testing.T) {
	page := newStartPage(t)
	check := func(status int) {
		t.Helper()
		for _, message := range []string{`{"action":"upload_start","files":[{"name":"a.txt","size":5}]}`, `{"action":"upload_start","upload_na`} {
			resp := postUpload(t, page.url, "start", message, nil)
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode != status || strings.TrimSpace(string(body)) != http.StatusText(status) {
				t.Errorf("%s: status %d with %q, want %d", message, resp.StatusCode, body, status)
			}
		}
	}
	check(http.StatusBadRequest)
	refusal := errors.New("no right")
	page.refusal.Store(&refusal)
	check(http.StatusForbidden)
}

// Core reads the first MiB of a message over HTTP.
func TestUploadStartWithTooManyNames(t *testing.T) {
	url := newStartPage(t).url
	file := `{"name":"` + strings.Repeat("n", 100) + `","type":"","size":5},`
	message := `{"action":"upload_start","upload_name":"direct","files":[` + strings.Repeat(file, maxUploadHandshakeBytes/len(file)+1) + strings.TrimSuffix(file, ",") + `]}`
	answer := startAnswer(t, newPerson(t, url).post(url, "start", message))
	if e := answer.Entries[0]; len(answer.Entries) != 1 || e.Valid || e.Error != cannotTakeUpload || len(e.ClientName) != 100 {
		t.Errorf("got %d entries, and the first is %+v", len(answer.Entries), e)
	}
}

// An app without uploads can still have an input with lvt-upload.
func TestUploadStartInAnAppWithoutUploads(t *testing.T) {
	srv := httptest.NewServer(Must(New("none", WithParseText(`<p>{{.Got}}</p>`))).Handle(addressController{}, AsState(&addressState{})))
	defer srv.Close()
	const message = `{"action":"upload_start","upload_name":"doc","files":[{"name":"a.txt","size":5}]}`
	for transport, answer := range map[string]string{"WebSocket": askOverWebSocket(t, srv.URL)(message), "HTTP": newPerson(t, srv.URL).post(srv.URL, "start", message)} {
		if e := startAnswer(t, answer).Entries[0]; e.Valid || e.ClientName != "a.txt" || !strings.Contains(e.Error, "not configured") {
			t.Errorf("%s: %s", transport, answer)
		}
	}
}

func TestRateLimitAnswersUploadStart(t *testing.T) {
	ask := askOverWebSocket(t, newStartPage(t, WithMessageRateLimit(0.001, 1)).url)
	const start = `{"action":"upload_start","upload_name":"preview","files":[{"name":"a.txt","size":5},{"name":"b.txt","size":5}]}`
	if first := startAnswer(t, ask(start)); len(first.Entries) != 2 || !first.Entries[0].Valid {
		t.Fatalf("the first start got %+v", first)
	}
	if e := startAnswer(t, ask(start)).Entries; len(e) != 1 || e[0].Valid || e[0].ClientName != "a.txt" || e[0].Error != tooManyRequests {
		t.Errorf("a start above the limit got %+v", e)
	}
	if frame := ask(`{"action":"act"}`); !strings.Contains(frame, "_rate_limit") {
		t.Errorf("an action above the limit got %s", frame)
	}
}

// Core refuses an empty file, and takes the other files of the choice.
func TestEmptyFileIsRefusedAlone(t *testing.T) {
	page := newStartPage(t)
	for _, mode := range []string{"volume", "direct", "proxied", "preview"} {
		message := `{"action":"upload_start","upload_name":"` + mode + `","files":[{"name":"empty.txt","type":"text/plain","size":0},{"name":"a.txt","type":"text/plain","size":5}]}`
		for transport, answer := range map[string]string{"WebSocket": askOverWebSocket(t, page.url)(message), "HTTP": newPerson(t, page.url).post(page.url, "start", message)} {
			e := startAnswer(t, answer).Entries
			if len(e) != 2 || e[0].Valid || e[0].Error != "size: the file is empty" || !e[1].Valid || e[1].ClientName != "a.txt" {
				t.Errorf("%s, %s: got %s", mode, transport, answer)
			}
		}
	}
	if files := page.takeAddressed(); !slices.Equal(files, []string{"a.txt", "a.txt"}) {
		t.Errorf("the storage gave addresses for %q", files)
	}
}
