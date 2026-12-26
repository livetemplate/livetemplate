package livetemplate

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
	fault     atomic.Pointer[error] // of the storage
	mu        sync.Mutex
	addressed []string // the files for which the storage gave an address
}

func (p *startPage) Presign(e *UploadEntry) (UploadMeta, error) {
	if err := p.fault.Load(); err != nil {
		return UploadMeta{}, *err
	}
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

var onlyText = []string{".txt"}

func newStartPage(t *testing.T, opts ...Option) *startPage {
	t.Helper()
	p := &startPage{}
	opts = append([]Option{
		WithUpload("volume", UploadConfig{Dir: t.TempDir(), Accept: onlyText}),
		WithUpload("direct", UploadConfig{Mode: UploadModeDirect, External: p, Accept: onlyText}),
		WithUpload("proxied", UploadConfig{Mode: UploadModeProxied, Accept: onlyText}),
		WithUpload("preview", UploadConfig{Mode: UploadModePreview, Accept: onlyText}),
		WithParseText(`<p>{{.Got}}</p>{{with .lvt}}<i>{{.UploadError "volume"}}{{.UploadError "direct"}}{{.UploadError "proxied"}}{{.UploadError "preview"}}</i>{{end}}`),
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
// message of the server that is an answer. An update that answers nothing has no "meta".
func askOverWebSocket(t *testing.T, url string) func(message string) string {
	t.Helper()
	ws := connectWS(t, "ws"+strings.TrimPrefix(url, "http"))
	frames := wsFrameReader(t, ws)
	return func(message string) string {
		t.Helper()
		sendText(t, ws, message)
		for {
			if frame := waitFrame(t, frames); !strings.HasPrefix(frame, `{"tree":`) || strings.Contains(frame, `"meta":`) {
				return frame
			}
		}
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
	}{
		"the guard refuses": {
			strings.Replace(good, `}]`, `},{"name":"b.txt","type":"text/plain","size":5}]`, 1),
			"direct", "a.txt", "no right", errors.New("no right")},
		"the guard does not find the page": {good, "direct", "a.txt", ErrNotFound.Error(), ErrNotFound},
		"a field that is not declared":     {strings.Replace(good, "direct", "nosuch", 1), "nosuch", "a.txt", `nosuch: upload "nosuch" not configured`, nil},
		"a size that is a text":            {strings.Replace(good, "5", `"5"`, 1), "direct", "a.txt", cannotTakeUpload, nil},
		"a negative size":                  {strings.Replace(good, "5", "-5", 1), "direct", "a.txt", cannotTakeUpload, nil},
		"a message that is cut off":        {strings.TrimSuffix(good, `ize":5}]}`), "direct", "a.txt", cannotTakeUpload, nil},
		"no files":                         {`{"action":"upload_start","upload_name":"direct","files":[]}`, "direct", "", cannotTakeUpload, nil},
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
			check("HTTP", p.post(page.url, "start", tc.message))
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

// The page shows the reason of each refusal at the field, and only the newest one.
func TestRefusedUploadStart(t *testing.T) {
	secret, forMembers := errors.New("dial tcp 192.0.2.7: secret"), error(NewFieldError("direct", errors.New("only for members")))
	noRight, stillNoRight := errors.New("no right"), errors.New("still no right")
	file := func(name string) string { return `{"name":"` + name + `","type":"","size":5}` }
	for slot, mode := range []string{"volume", "direct", "proxied", "preview"} {
		t.Run(mode, func(t *testing.T) {
			logs := captureErrorLogs(t)
			page := newStartPage(t, WithMessageRateLimit(0.001, 9))
			ws := connectWS(t, "ws"+strings.TrimPrefix(page.url, "http"))
			frames := wsFrameReader(t, ws)
			start := func(files string) {
				t.Helper()
				sendText(t, ws, `{"action":"upload_start","upload_name":"`+mode+`","files":[`+files+`]}`)
				startAnswer(t, waitFrame(t, frames))
			}
			shows := func(what, reason string) {
				t.Helper()
				want := fmt.Sprintf(`{"tree":{"1":{"%d":"%s`, slot, reason)
				if update := waitFrame(t, frames); !strings.HasPrefix(update, want) {
					t.Errorf("%s: the update is %s, want %s", what, update, want)
				}
			}

			start(file("a.png"))
			shows("a wrong type", "type: file type not accepted")
			page.refusal.Store(&noRight)
			start(file("a.txt") + "," + file("b.txt"))
			shows("the guard", "no right")
			page.refusal.Store(&stillNoRight)
			start("")
			shows("no files", "still no right")
			page.refusal.Store(nil)
			start("")
			shows("an unreadable start", cannotTakeUpload)
			start(file("a.txt"))
			shows("a good start", `"`)
			if mode == "direct" {
				page.fault.Store(&secret)
				start(file("a.txt"))
				shows("a storage with an error", cannotTakeUpload)
				page.fault.Store(&forMembers)
				start(file("a.txt"))
				shows("a storage with a text for the user", "only for members")
				page.fault.Store(nil)
				if got := logs.String(); strings.Count(got, "secret") != 1 || strings.Contains(got, "only for members") {
					t.Errorf("the log has %s", got)
				}
			} else {
				start(file("a.txt"))
				start(file("a.txt"))
			}
			start(file("a.png"))
			shows("a wrong type again", "type: file type not accepted")
			sendText(t, ws, `{"action":"act"}`)
			waitFrame(t, frames)
			start(file("a.txt"))
			shows("the rate limit", tooManyRequests)
			start(file("a.txt"))
			sendText(t, ws, `{"action":"act"}`)
			if next := waitFrame(t, frames); !strings.Contains(next, "_rate_limit") {
				t.Errorf("a second start above the rate limit gives %s", next)
			}
		})
	}
}

// The error of a folder has a path of the server.
func TestUploadStartWithoutFolder(t *testing.T) {
	logs := captureErrorLogs(t)
	noFolder := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(noFolder, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	page := newStartPage(t, WithUpload("kept", UploadConfig{Dir: filepath.Join(noFolder, "below")}), WithParseText(`<p>{{.lvt.Error "kept"}}</p>`))
	answer := askOverWebSocket(t, page.url)(`{"action":"upload_start","upload_name":"kept","files":[{"name":"a.txt","size":5}]}`)
	if e := startAnswer(t, answer).Entries[0]; e.Valid || e.Error != cannotTakeUpload || !strings.Contains(logs.String(), noFolder) {
		t.Errorf("got %+v, and the log has %s", e, logs)
	}

	for _, accept := range []string{"application/json", "text/html"} {
		body, contentType := formWithFile(t, "kept", "a.txt", "hello")
		status, answer := postForm(t, page.url, body, contentType, accept)
		if status != http.StatusOK || strings.Contains(answer, noFolder) || !strings.Contains(answer, cannotTakeUpload) {
			t.Errorf("%s: status %d with %s", accept, status, answer)
		}
	}
}

func formWithFile(t *testing.T, field, name, text string) (body *bytes.Buffer, contentType string) {
	t.Helper()
	body = &bytes.Buffer{}
	form := multipart.NewWriter(body)
	file, err := form.CreateFormFile(field, name)
	if err == nil {
		_, err = file.Write([]byte(text))
	}
	if err = errors.Join(err, form.Close()); err != nil {
		t.Fatal(err)
	}
	return body, form.FormDataContentType()
}

// postForm sends one request, and follows no redirect.
func postForm(t *testing.T, url string, body io.Reader, contentType, accept string) (status int, answer string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url+"/", body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Accept", accept)
	if contentType == "application/json" {
		req.Header.Set("X-Lvt-Upload", "start")
	}
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	text, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(text)
}

// A guard can send the browser to the login page, and the redirect is then the only answer.
func TestGuardRedirectsAnUpload(t *testing.T) {
	for _, refusal := range []error{nil, errors.New("no right")} {
		p := &startPage{}
		srv := httptest.NewServer(Must(New("start", WithParseText(`<p>{{.Got}}</p>`), WithUpload("doc", UploadConfig{Mode: UploadModeDirect, External: p}),
			WithUpload("scan", UploadConfig{Mode: UploadModeProxied}))).Handle(addressController{}, AsState(&addressState{}), WithActionGuard(func(ctx *Context) error {
			return errors.Join(ctx.Redirect("/login", http.StatusSeeOther), refusal)
		})))
		defer srv.Close()
		form, formType := formWithFile(t, "scan", "a.txt", "hello")
		for _, c := range []struct {
			body        io.Reader
			contentType string
		}{
			{strings.NewReader(`{"action":"upload_start","upload_name":"doc","files":[{"name":"a.txt","size":5}]}`), "application/json"},
			{form, formType},
		} {
			if status, answer := postForm(t, srv.URL, c.body, c.contentType, "application/json"); status != http.StatusSeeOther || answer != "" {
				t.Errorf("%s, guard says %v: status %d with %q", c.contentType, refusal, status, answer)
			}
		}
		if files := p.takeAddressed(); len(files) != 0 {
			t.Errorf("the storage gave an address for %q", files)
		}
	}
}

type hasState struct {
	N   int
	Has string
}

type hasApp struct{}

func (hasApp) Look(s hasState, ctx *Context) (hasState, error) {
	s.N++
	s.Has = fmt.Sprint(s.N, ctx.HasUploads("volume"), ctx.HasUploads("direct"), ctx.HasUploads("proxied"), ctx.HasUploads("preview"))
	return s, nil
}

func (hasApp) OnUpload(*UploadPart, *Context) error { return nil }

// As in v0.39, a file that the guard refused does not count as an upload, and one with a
// wrong type counts where core makes its entry before the bytes come.
func TestHasUploadsAfterARefusal(t *testing.T) {
	var guard atomic.Bool
	srv := httptest.NewServer(Must(New("count", WithParseText(`<p>{{.Has}}</p>`),
		WithUpload("volume", UploadConfig{Dir: t.TempDir(), Accept: onlyText}), WithUpload("direct", UploadConfig{Mode: UploadModeDirect, External: uniqueAddress{}, Accept: onlyText}),
		WithUpload("proxied", UploadConfig{Mode: UploadModeProxied, Accept: onlyText}), WithUpload("preview", UploadConfig{Mode: UploadModePreview, Accept: onlyText}),
	)).Handle(hasApp{}, AsState(&hasState{}), WithActionGuard(func(ctx *Context) error {
		if guard.Load() && ctx.Action() == "upload_start" {
			return errors.New("no right")
		}
		return nil
	})))
	defer srv.Close()
	ask := askOverWebSocket(t, srv.URL)
	start := func(file string) {
		for _, field := range []string{"volume", "direct", "proxied", "preview"} {
			startAnswer(t, ask(`{"action":"upload_start","upload_name":"`+field+`","files":[`+file+`]}`))
		}
	}
	look := func(what, want string) {
		t.Helper()
		if got := ask(`{"action":"look"}`); !strings.Contains(got, want) {
			t.Errorf("%s: %s, want %s", what, got, want)
		}
	}
	guard.Store(true)
	start(`{"name":"a.txt","type":"text/plain","size":5}`)
	guard.Store(false)
	look("the guard", "1 false false false false")
	start(`{"name":"a.txt","type":"text/plain","size":0}`)
	look("an empty file", "2 false false false false")
	start(`{"name":"a.png","type":"image/png","size":5}`)
	look("a wrong type", "3 true true false false")
}

var failsOnce atomic.Bool

type onceState struct{ N int }

func (s onceState) Text() (string, error) {
	if failsOnce.Swap(false) {
		return "", errors.New("not now")
	}
	return fmt.Sprint(s.N), nil
}

type onceApp struct{}

func (onceApp) Add(s onceState, _ *Context) (onceState, error) { return onceState{s.N + 1}, nil }

// The page keeps its files in an update that changes only the state of the uploads. So
// "uploads" must not be in an update with new data.
func TestUpdateOfUploadsOnly(t *testing.T) {
	srv := httptest.NewServer(Must(New("once", WithParseText(`<p>{{.Text}}</p><i>{{.lvt.UploadError "doc"}}</i>`), WithUpload("doc", UploadConfig{Accept: onlyText, Dir: t.TempDir()}))).Handle(onceApp{}, AsState(&onceState{})))
	defer srv.Close()
	ws := connectWS(t, "ws"+strings.TrimPrefix(srv.URL, "http"))
	frames := wsFrameReader(t, ws)
	ask := func(message string) string { sendText(t, ws, message); return waitFrame(t, frames) }
	refused := func(name string) string {
		ask(`{"action":"upload_start","upload_name":"doc","files":[{"name":"a.` + name + `","type":"","size":5}]}`)
		return waitFrame(t, frames)
	}
	const mark = `"uploads":true`
	if got := refused("png"); !strings.Contains(got, mark) {
		t.Errorf("after a refusal: %s", got)
	}
	if got := ask(`{"action":"add"}`); strings.Contains(got, mark) {
		t.Errorf("after an action: %s", got)
	}
	if got := refused("jpg"); !strings.Contains(got, mark) {
		t.Errorf("after a refusal: %s", got)
	}
	failsOnce.Store(true)
	ask(`{"action":"add"}`)
	if got := refused("png"); strings.Contains(got, mark) || !strings.Contains(got, `"0":"2"`) {
		t.Errorf("the page did not show the last action: %s", got)
	}
}

// The browser can get two answers in the wrong sequence. "order" tells it.
func TestOrderOfHTTPAnswers(t *testing.T) {
	srv := httptest.NewServer(Must(New("once", WithParseText(`<p>{{.Text}}</p>`))).Handle(onceApp{}, AsState(&onceState{})))
	defer srv.Close()
	p := newPerson(t, srv.URL)
	var last uint64
	for range 3 {
		var answer UpdateResponse
		text := p.post(srv.URL, "", `{"action":"add"}`)
		if err := json.Unmarshal([]byte(text), &answer); err != nil || answer.Order <= last || answer.Order > 1<<53 {
			t.Fatalf("after the order %d: %v %s", last, err, text)
		}
		last = answer.Order
	}
}
