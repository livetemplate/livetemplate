package livetemplate

import (
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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
	Sealed   string `json:"sealed"`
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

func (p *person) docFile(url string) givenFile {
	p.Helper()
	e := p.start(url, "a.txt")[0]
	if !e.Valid || e.External == nil || e.Sealed == "" {
		p.Fatalf("no address: %+v", e)
	}
	return e
}

// complete sends what the client sends.
func (p *person) complete(url, field string, files ...givenFile) string {
	p.Helper()
	entries := make([]string, len(files))
	for i, f := range files {
		entries[i] = fmt.Sprintf(`{"client_name":"a.txt","sealed":%q}`, f.Sealed)
	}
	return p.post(url, "complete", fmt.Sprintf(`{"action":"upload_complete","upload_name":%q,"entries":[%s]}`, field, strings.Join(entries, ",")))
}

const refusedAddress = "the upload is not known or too old"

// plain is an answer as the browser shows it.
func plain(answer string) string {
	return html.UnescapeString(strings.NewReplacer(`\u0026`, "&", `\u003c`, "<", `\u003e`, ">").Replace(answer))
}

func wantAccepted(t *testing.T, answer string, file givenFile) {
	t.Helper()
	if address := file.External.URL; !strings.Contains(plain(answer), "[doc a.txt application/octet-stream 5 "+address+"]") {
		t.Errorf("the action did not get %s: %s", address, answer)
	}
}

func wantRefused(t *testing.T, answer string) {
	t.Helper()
	if strings.Contains(answer, "https://") || strings.Contains(answer, "http://") {
		t.Errorf("the action got an address: %.500s", answer)
	}
	if !strings.Contains(answer, `"success":false`) || !strings.Contains(answer, refusedAddress) {
		t.Errorf("no error: %.500s", answer)
	}
}

func TestDirectAddressMustBeGiven(t *testing.T) {
	for _, opts := range [][]Option{nil, {WithWebSocketDisabled()}} {
		t.Run(fmt.Sprintf("options=%d", len(opts)), func(t *testing.T) {
			url := addressServer(t, opts...).URL
			p := newPerson(t, url)
			evil := givenFile{Sealed: "https://evil.example/x"}
			for _, field := range []string{"doc", "scan", "pass"} {
				answer := p.complete(url, field, evil)
				if !strings.Contains(answer, `"success":false`) || strings.Contains(answer, "https://") {
					t.Errorf("%s is not refused: %s", field, answer)
				}
			}
			answer := p.complete(url, "doc", evil)
			wantRefused(t, answer)
			if n := strings.Count(answer, refusedAddress); n != 3 { // meta, .lvt.Error and .lvt.UploadError
				t.Errorf("the error is in %d places, want 3: %s", n, answer)
			}

			file := p.docFile(url)
			wantRefused(t, p.complete(url, "photo", file))
			wantRefused(t, newPerson(t, url).complete(url, "doc", file))
			wantRefused(t, (&person{T: t}).complete(url, "doc", file)) // no cookie
			wantAccepted(t, p.complete(url, "doc", file), file)
			wantAccepted(t, p.complete(url, "doc", file), file) // the browser got no answer to the first one
		})
	}
}

// All of a file is the one of the start. What the browser says at the end does not count.
func TestDirectUploadKeepsItsFile(t *testing.T) {
	url := addressServer(t).URL
	p := newPerson(t, url)
	file := p.docFile(url)
	answer := p.post(url, "complete", fmt.Sprintf(`{"action":"upload_complete","upload_name":"doc","entries":[`+
		`{"client_name":"../x.exe","type":"image/png","size":101,"ref":"https://evil.example/x","sealed":%q}]}`, file.Sealed))
	wantAccepted(t, answer, file)
	if strings.Contains(answer, "x.exe") || strings.Contains(answer, "evil") {
		t.Errorf("the action got what the browser said: %s", answer)
	}
}

// An open page of an older client sends the address, and not the file of the start.
func TestDirectUploadOfAnOlderClient(t *testing.T) {
	url := addressServer(t).URL
	p := newPerson(t, url)
	address := p.docFile(url).External.URL
	wantRefused(t, p.post(url, "complete", fmt.Sprintf(`{"action":"upload_complete","upload_name":"doc","entries":[{"client_name":"a.txt","type":"","size":5,"ref":%q}]}`, address)))
}

// Two handlers can share a session. Each has its own guard and its own storage, so an
// address of one page is no use on another page.
func TestDirectAddressStaysOnItsPage(t *testing.T) {
	handler := func(t *testing.T) http.Handler { return addressServer(t).Config.Handler }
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
			file := p.docFile(first.URL + "/pub")
			wantRefused(t, p.complete(first.URL+"/adm", "doc", file))
			wantAccepted(t, p.complete(second.URL+"/pub", "doc", file), file)
			wantAccepted(t, p.complete(second.URL+"/pub/?tab=2&x=", "doc", file), file)
		})
	}
}

// Two hosts can have different handlers at one path.
func TestDirectAddressStaysAtItsTemplate(t *testing.T) {
	public, admin := namedAddressServer(t, "public").URL, namedAddressServer(t, "admin").URL
	p := newPerson(t, public)
	file := p.docFile(public)
	wantRefused(t, p.complete(admin, "doc", file))
	wantAccepted(t, p.complete(public, "doc", file), file)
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
				size := 5
				if name == "size" {
					size = 6
				}
				if answer := plain(p.complete(srv.URL, "doc", e)); !strings.Contains(answer, fmt.Sprintf("[doc a.txt application/octet-stream %d %s]", size, e.External.URL)) {
					t.Errorf("the action did not get the file of the start: %s", answer)
				}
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
	for i, size := range []int{5, 9} {
		answer, address := p.complete(url, "doc", reply.Entries[i]), reply.Entries[i].External.URL
		if !strings.Contains(plain(answer), fmt.Sprintf("1 files [doc a.txt  %d %s]", size, address)) {
			t.Errorf("the action did not get %s: %s", address, answer)
		}
	}
}

// The client ends an upload over HTTP if the connection that knew the file is gone.
func TestDirectUploadOutlivesItsSocket(t *testing.T) {
	srv := addressServer(t, WithAuthenticator(&fixedGroupAuth{groupID: t.Name()}))
	u := connectUploader(t, "ws"+strings.TrimPrefix(srv.URL, "http")+"/", "")
	file := u.startDoc()
	_ = u.ws.Close()
	wantAccepted(t, (&person{T: t}).complete(srv.URL, "doc", file), file)
}
