package livetemplate

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

type wholeState struct{ Got string }

type wholeController struct{}

// UploadScanComplete shows the size of each file that arrived.
func (wholeController) UploadScanComplete(s wholeState, ctx *Context) (wholeState, error) {
	s.Got = ""
	for _, e := range ctx.GetCompletedUploads("scan") {
		info, err := os.Stat(e.TempPath)
		if err != nil {
			return s, err
		}
		s.Got += fmt.Sprintf("[%s %d]", e.ClientName, info.Size())
	}
	return s, nil
}

// uploader sends what the client sends: no wait between messages.
type uploader struct {
	*testing.T
	ws       *websocket.Conn
	dir      string
	messages chan []byte
}

func newUploader(t *testing.T, cfg UploadConfig, opts ...Option) *uploader {
	t.Helper()
	cfg.Dir = t.TempDir()
	return connectUploader(t, uploadServer(t, cfg, opts...), cfg.Dir)
}

func uploadServer(t *testing.T, cfg UploadConfig, opts ...Option) (url string) {
	t.Helper()
	opts = append([]Option{WithAuthenticator(&fixedGroupAuth{groupID: strings.ReplaceAll(t.Name(), "/", "-")}), WithUpload("scan", cfg), WithParseText(`<p>{{.Got}}</p><i>{{.lvt.UploadError "scan"}}</i>`)}, opts...)
	tmpl := Must(New("whole", opts...))
	srv := httptest.NewServer(tmpl.Handle(wholeController{}, AsState(&wholeState{})))
	t.Cleanup(srv.Close)
	return "ws" + strings.TrimPrefix(srv.URL, "http") + "/"
}

func connectUploader(t *testing.T, url, dir string) *uploader {
	t.Helper()
	u := &uploader{t, connectWS(t, url), dir, make(chan []byte, 1000)}
	t.Cleanup(func() { _ = u.ws.Close() })
	if err := u.ws.SetReadDeadline(time.Time{}); err != nil { // connectWS gives the whole test 5 seconds
		t.Fatal(err)
	}
	go func() {
		defer close(u.messages)
		for {
			_, b, err := u.ws.ReadMessage()
			if err != nil {
				return
			}
			u.messages <- b
		}
	}()
	return u
}

func (u *uploader) send(v map[string]any) {
	u.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		u.Fatal(err)
	}
	if err := u.ws.WriteMessage(websocket.TextMessage, b); err != nil {
		u.Fatal(err)
	}
}

// wait returns the next message that has text in it.
func (u *uploader) wait(text string) []byte {
	u.Helper()
	timeout := time.After(10 * time.Second)
	for {
		select {
		case b, ok := <-u.messages:
			if !ok {
				u.Fatalf("the socket closed before a message with %q", text)
			}
			if bytes.Contains(b, []byte("_rate_limit")) && text != "_rate_limit" {
				u.Fatalf("the rate limit refused a message: %s", b)
			}
			if bytes.Contains(b, []byte(text)) {
				return b
			}
		case <-timeout:
			u.Fatalf("no message with %q in 10 seconds", text)
		}
	}
}

func (u *uploader) start(sizes ...int) []string {
	u.Helper()
	files := make([]any, len(sizes))
	for i, size := range sizes {
		files[i] = map[string]any{"name": fmt.Sprintf("%d.bin", i), "type": "application/pdf", "size": size}
	}
	u.send(map[string]any{"action": "upload_start", "upload_name": "scan", "files": files})
	var reply struct {
		Entries []struct {
			ID    string `json:"entry_id"`
			Valid bool   `json:"valid"`
			Error string `json:"error"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(u.wait(`"entries"`), &reply); err != nil {
		u.Fatal(err)
	}
	var ids []string
	for _, e := range reply.Entries {
		if !e.Valid {
			u.Fatalf("the server refused a file: %s", e.Error)
		}
		ids = append(ids, e.ID)
	}
	return ids
}

func (u *uploader) chunk(id string, size int) {
	u.Helper()
	u.send(map[string]any{"action": "upload_chunk", "entry_id": id, "total": 1,
		"chunk_base64": base64.StdEncoding.EncodeToString(make([]byte, size))})
}

func (u *uploader) complete(id string) {
	u.Helper()
	u.send(map[string]any{"action": "upload_complete", "upload_name": "scan", "entry_ids": []string{id}})
}

func (u *uploader) wantFiles(n int) {
	u.Helper()
	files := 0
	err := filepath.WalkDir(u.dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			files++
		}
		return err
	})
	if err != nil {
		u.Fatal(err)
	}
	if files != n {
		u.Errorf("the upload folder has %d files, want %d", files, n)
	}
}

// The default rate limit is 10 messages per second. It must drop no part of a
// file, or the file arrives cut short.
func TestLargeUploadArrivesWhole(t *testing.T) {
	const size, chunk = 16 << 20, 256 << 10
	u := newUploader(t, UploadConfig{})
	id := u.start(size)[0]
	for range size / chunk {
		u.chunk(id, chunk)
	}
	u.complete(id)
	u.wait(fmt.Sprintf("[0.bin %d]", size))
}

func TestManySmallUploadsArrive(t *testing.T) {
	const files = 60
	u := newUploader(t, UploadConfig{})
	sizes := make([]int, files)
	for i := range sizes {
		sizes[i] = i + 1
	}
	for i, id := range u.start(sizes...) {
		u.chunk(id, sizes[i])
		u.complete(id)
	}
	u.wait(fmt.Sprintf("[%d.bin %d]", files-1, files))
	u.wantFiles(files)
}

func TestUploadOfAnotherSizeIsRefused(t *testing.T) {
	for name, sent := range map[string]int{"fewer bytes": 9, "more bytes": 11} {
		t.Run(name, func(t *testing.T) {
			u := newUploader(t, UploadConfig{MaxEntries: 1, MaxFileSize: 10})
			id := u.start(10)[0]
			u.chunk(id, sent)
			u.complete(id)
			b := u.wait(`"action":"upload_scan_complete"`)
			if !bytes.Contains(b, []byte(`"success":false`)) || !bytes.Contains(b, []byte(`"scan":"`)) || !bytes.Contains(b, []byte("did not arrive complete")) {
				t.Errorf("the answer does not say that the file failed: %s", b)
			}
			if bytes.Contains(b, []byte("[0.bin")) {
				t.Errorf("the action got the file: %s", b)
			}
			u.wantFiles(0)

			// The refused file takes no place.
			id = u.start(10)[0]
			u.chunk(id, 10)
			u.complete(id)
			u.wait("[0.bin 10]")
			u.wantFiles(1)
		})
	}
}

// A broken chunk ends its upload, so a client cannot send them without limit.
func TestBrokenChunkEndsTheUpload(t *testing.T) {
	for name, data := range map[string]string{"empty": "\n", "no base64": "%"} {
		t.Run(name, func(t *testing.T) {
			u := newUploader(t, UploadConfig{}, WithMessageRateLimit(1, 3))
			id := u.start(10)[0]
			for range 10 {
				u.send(map[string]any{"action": "upload_chunk", "entry_id": id, "total": 10, "chunk_base64": data})
			}
			u.wait("did not arrive complete")
			u.wait("_rate_limit")
			u.wantFiles(0)
		})
	}
}

// A chunk after the end changes nothing: the file belongs to the app now.
func TestChunkAfterTheEnd(t *testing.T) {
	u := newUploader(t, UploadConfig{})
	id := u.start(10)[0]
	u.chunk(id, 10)
	u.complete(id)
	u.wait("[0.bin 10]")
	u.chunk(id, 1)
	next := u.start(5)[0] // answered after the chunk
	u.chunk(next, 5)
	u.complete(next)
	u.wait("[0.bin 10]")
	u.wantFiles(2)
}

// Only messages of an accepted upload are free.
func TestRateLimitCountsUnknownUploads(t *testing.T) {
	for _, action := range []string{"upload_chunk", "upload_complete", "cancel_upload"} {
		t.Run(action, func(t *testing.T) {
			u := newUploader(t, UploadConfig{}, WithMessageRateLimit(1, 2))
			for range 5 {
				u.send(map[string]any{"action": action, "upload_name": "scan", "entry_id": "x", "entry_ids": []string{"x"}, "chunk_base64": "AA==", "total": 1})
			}
			u.wait("_rate_limit")
		})
	}
}

// An accepted upload has a budget for its size, so tiny chunks count.
func TestRateLimitCountsTinyChunks(t *testing.T) {
	u := newUploader(t, UploadConfig{}, WithMessageRateLimit(1, 3))
	id := u.start(100 << 10)[0]
	for range 20 {
		u.chunk(id, 1)
	}
	u.wait("_rate_limit")
}

// The page shows the error at once, and not only after the last chunk.
func TestFailedWriteShowsTheError(t *testing.T) {
	u := newUploader(t, UploadConfig{}, WithMessageRateLimit(1, 4))
	id := u.start(100 << 10)[0]
	if err := os.Remove(filepath.Join(u.dir, "scan", id)); err != nil {
		t.Fatal(err)
	}
	u.chunk(id, 16<<10)
	u.wait("did not arrive complete")

	// The user tries again while the client still sends the first file. Those
	// chunks do not count, because wait stops at an answer of the rate limit.
	next := u.start(10)[0]
	if b := u.wait(`"tree"`); !bytes.Contains(b, []byte(`"1":""`)) {
		t.Errorf("the old error is still on the page: %s", b)
	}
	for range 6 {
		u.chunk(id, 16<<10)
	}
	u.complete(id)
	if b := u.wait(`"action":"upload_scan_complete"`); !bytes.Contains(b, []byte(`"success":false`)) {
		t.Errorf("the answer for the first file does not say that it failed: %s", b)
	}
	u.chunk(next, 10)
	u.complete(next)
	u.wait("[0.bin 10]")
}

// A tab that closes removes its own files, and no file of another tab.
func TestClosedTabKeepsTheUploadOfAnother(t *testing.T) {
	url := uploadServer(t, UploadConfig{})
	one, two := connectUploader(t, url, ""), connectUploader(t, url, "")
	gone, id := two.start(10)[0], one.start(10)[0]
	two.chunk(gone, 5)
	one.chunk(id, 5)
	one.wait("upload_progress")
	_ = two.ws.Close()
	for start := time.Now(); ; time.Sleep(10 * time.Millisecond) {
		if files, _ := filepath.Glob(filepath.Join(".uploads", ".tmp", "*", "scan", gone)); len(files) == 0 {
			break
		}
		if time.Since(start) > 5*time.Second {
			t.Fatal("the closed tab left its file")
		}
	}
	one.chunk(id, 5)
	one.complete(id)
	one.wait("[0.bin 10]")
}

// A connection that ends during an upload leaves no part of the file in the
// folder of the app.
func TestClosedTabLeavesNoPart(t *testing.T) {
	u := newUploader(t, UploadConfig{})
	ids := u.start(10, 10)
	u.chunk(ids[0], 10)
	u.complete(ids[0])
	u.chunk(ids[1], 5)
	u.wait("[0.bin 10]")
	_ = u.ws.Close()
	part := filepath.Join(u.dir, "scan", ids[1])
	for start := time.Now(); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(part); os.IsNotExist(err) {
			break
		}
		if time.Since(start) > 5*time.Second {
			t.Fatal("a part of the file is still there")
		}
	}
	u.wantFiles(1)
}

// A refused file does not take the place of the next one.
func TestRefusedFileTakesNoPlace(t *testing.T) {
	u := newUploader(t, UploadConfig{MaxEntries: 2, MaxFileSize: 10})
	first := u.start(10)[0]
	file := func(name string, size int) any {
		return map[string]any{"name": name, "type": "application/pdf", "size": size}
	}
	u.send(map[string]any{"action": "upload_start", "upload_name": "scan", "files": []any{file("large.bin", 11), file("good.bin", 10)}})
	if b := u.wait(`"valid":false`); !bytes.Contains(b, []byte(`"valid":true`)) {
		t.Errorf("the server refused the good file: %s", b)
	}
	u.chunk(first, 10)
	u.complete(first)
	u.wait("[0.bin 10]")
}

// The answer has a type, so the client does not take it for an update.
func TestCancelledUploadHasAType(t *testing.T) {
	u := newUploader(t, UploadConfig{})
	id := u.start(10)[0]
	u.send(map[string]any{"action": "cancel_upload", "entry_id": id})
	u.wait(`{"type":"upload_cancelled","entry_id":"` + id + `","success":true}`)
}

// A choice that core refuses gets a reason, and changes no file that is there.
func TestRefusedChoiceChangesNothing(t *testing.T) {
	u := newUploader(t, UploadConfig{MaxEntries: 2, MaxFileSize: 10})
	id := u.start(5)[0]
	u.chunk(id, 5)
	u.complete(id)
	u.wait("[0.bin 5]")
	for reason, sizes := range map[string][]int{"too many files: 3 exceeds maximum 2": {1, 2, 3}, "11 bytes exceeds maximum 10 bytes": {11}} {
		files := make([]any, len(sizes))
		for i, size := range sizes {
			files[i] = map[string]any{"name": "new.bin", "type": "application/pdf", "size": size}
		}
		u.send(map[string]any{"action": "upload_start", "upload_name": "scan", "files": files})
		b := u.wait(`"entries"`)
		if bytes.Count(b, []byte(reason)) != 1 || bytes.Contains(b, []byte(`"valid":true`)) {
			t.Errorf("want one time the reason %q: %s", reason, b)
		}
		u.wantFiles(1)
	}
	id = u.start(7)[0]
	u.chunk(id, 7)
	u.complete(id)
	if b := u.wait("[0.bin 7]"); !bytes.Contains(b, []byte("[0.bin 5]")) {
		t.Errorf("the first file is gone: %s", b)
	}
	u.wantFiles(2)
}

// One message can name many files, so the refusal of them all is one short answer.
func TestTooManyFilesGetOneAnswer(t *testing.T) {
	const count = 20_000
	body := `{"action":"upload_start","upload_name":"doc","files":[` + strings.Repeat(`{"name":"a","size":1},`, count-1) + `{"name":"a","size":1}]}`
	for name, tc := range map[string]struct {
		cfg   UploadConfig
		limit int
	}{
		"volume":               {UploadConfig{MaxEntries: 1}, 1},
		"proxied":              {UploadConfig{MaxEntries: 1, Mode: UploadModeProxied}, 1},
		"preview":              {UploadConfig{MaxEntries: 1, Mode: UploadModePreview}, 1},
		"direct":               {UploadConfig{MaxEntries: 1, Mode: UploadModeDirect, External: uniqueAddress{}}, 1},
		"direct without limit": {UploadConfig{Mode: UploadModeDirect, External: uniqueAddress{}}, maxDirectFiles},
	} {
		want := func(transport, answer string) {
			t.Helper()
			reason := fmt.Sprintf("too many files: %d exceeds maximum %d", count, tc.limit)
			if len(answer) > 1000 || strings.Count(answer, `"entry_id"`) != 1 || !strings.Contains(answer, reason) || !strings.Contains(answer, `"client_name":"a"`) {
				t.Errorf("%s, %s: want one entry with %q, got %d bytes: %.300s", name, transport, reason, len(answer), answer)
			}
		}
		url := addressServer(t, WithUpload("doc", tc.cfg)).URL
		want("HTTP", newPerson(t, url).post(url, "start", body))
		if tc.cfg.MaxEntries > 0 { // a WebSocket has no limit of its own
			u := connectUploader(t, "ws"+strings.TrimPrefix(url, "http")+"/", "")
			if err := u.ws.WriteMessage(websocket.TextMessage, []byte(body)); err != nil {
				t.Fatal(err)
			}
			want("WebSocket", string(u.wait(`"entries"`)))
		}
	}
}

// A field without a limit of its own takes maxDirectFiles in one message over HTTP.
func TestDirectStartTakesTheMostFiles(t *testing.T) {
	var given atomic.Int64
	url := addressServer(t, WithUpload("doc", UploadConfig{Mode: UploadModeDirect, External: presignFunc(func(*UploadEntry) (UploadMeta, error) {
		return UploadMeta{URL: fmt.Sprint("https://b.example/", given.Add(1))}, nil
	})})).URL
	for count, valid := range map[int]int{maxDirectFiles: maxDirectFiles, maxDirectFiles + 1: 0} {
		p := newPerson(t, url)
		given.Store(0)
		files := strings.Join(slices.Repeat([]string{`{"name":"a","type":"","size":1}`}, count), ",")
		answer := p.post(url, "start", `{"action":"upload_start","upload_name":"doc","files":[`+files+`]}`)
		if got := strings.Count(answer, `"valid":true`); got != valid {
			t.Errorf("%d files: %d got an address, want %d: %.300s", count, got, valid, answer)
		}
		if n := given.Load(); n != int64(valid) {
			t.Errorf("%d files: the presigner made %d addresses, want %d", count, n, valid)
		}
		if isRefused := strings.Contains(answer, "too many files"); isRefused != (valid == 0) {
			t.Errorf("%d files: %.300s", count, answer)
		}
	}
}

// The first page has no connection, so no field has a file yet.
func TestFirstPageCountsNoUploads(t *testing.T) {
	tmpl := Must(New("count", WithUpload("scan", UploadConfig{}),
		WithParseText(`<p>{{len (.lvt.Uploads "scan")}} {{len (.lvt.Uploads "unknown")}}{{range .lvt.Uploads "scan"}}file{{else}} none{{end}}</p>`)))
	srv := httptest.NewServer(tmpl.Handle(wholeController{}, AsState(&wholeState{})))
	defer srv.Close()
	resp, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	page, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(page), "<p>0 0 none</p>") {
		t.Errorf("status %d, want 200 and no files: %s", resp.StatusCode, page)
	}
}

// pathController changes the path of each file that arrived.
type pathController struct{ path string }

func (c pathController) UploadScanComplete(s wholeState, ctx *Context) (wholeState, error) {
	for _, e := range ctx.GetCompletedUploads("scan") {
		s.Got = "saved"
		e.TempPath = c.path
	}
	return s, nil
}

// A browser can cancel an upload after its end, when the app has changed TempPath.
func TestCancelRemovesOnlyTheUpload(t *testing.T) {
	precious := filepath.Join(t.TempDir(), "precious")
	if err := os.WriteFile(precious, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, path string
		left       int
	}{
		{"the app names its own file", precious, 1},
		{"the app clears the path to keep the file", "", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			tmpl := Must(New("cancel", WithUpload("scan", UploadConfig{Dir: dir}), WithParseText(`<p>{{.Got}}</p>`)))
			srv := httptest.NewServer(tmpl.Handle(pathController{tc.path}, AsState(&wholeState{})))
			t.Cleanup(srv.Close)
			u := connectUploader(t, "ws"+strings.TrimPrefix(srv.URL, "http")+"/", dir)

			done, open := u.start(4)[0], u.start(4)[0]
			u.chunk(done, 4)
			u.complete(done)
			u.wait("saved")
			for _, id := range []string{done, open} {
				u.send(map[string]any{"action": "cancel_upload", "entry_id": id})
				u.wait(id)
			}
			if _, err := os.Stat(precious); err != nil {
				t.Errorf("the file of the app: %v", err)
			}
			u.wantFiles(tc.left)
		})
	}
}

// A presigner can set TempPath too. Core made no file for a Direct upload, so it changes and
// removes none, and the upload ends without chunks.
func TestDirectUploadLeavesTheFileOfTheApp(t *testing.T) {
	for _, tc := range []struct {
		name string
		end  func(u *uploader, id string)
		want string // in the answer
	}{
		{"the normal end", func(u *uploader, id string) { u.complete(id) }, "[0.bin 4]"},
		{"a cancel", func(u *uploader, id string) { u.send(map[string]any{"action": "cancel_upload", "entry_id": id}) }, "success"},
		{"a chunk", func(u *uploader, id string) { u.chunk(id, 4) }, "did not arrive complete"},
		{"a chunk that is too long", func(u *uploader, id string) { u.chunk(id, 5) }, "did not arrive complete"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			precious := filepath.Join(t.TempDir(), "precious")
			if err := os.WriteFile(precious, []byte("gold"), 0o600); err != nil {
				t.Fatal(err)
			}
			u := newUploader(t, UploadConfig{Mode: UploadModeDirect, External: presignFunc(func(e *UploadEntry) (UploadMeta, error) {
				e.TempPath = precious
				return UploadMeta{URL: "https://bucket.example/a"}, nil
			})})
			tc.end(u, u.start(4)[0])
			u.wait(tc.want)
			if got, err := os.ReadFile(precious); err != nil || string(got) != "gold" {
				t.Errorf("the file of the app has %q (%v)", got, err)
			}
		})
	}
}

// A browser can fill a field and then announce many files again and again.
func TestFullFieldRefusesManyFilesFast(t *testing.T) {
	const limit = 20_000
	u := newUploader(t, UploadConfig{Mode: UploadModePreview, MaxEntries: limit})
	files := make([]any, limit)
	for i := range files {
		files[i] = map[string]any{"name": "a", "size": 1}
	}
	refused := fmt.Sprintf(`"valid":false,"error":"count: too many files: %d exceeds maximum %d"`, limit+1, limit)
	for i, want := range []string{`"valid":true`, refused, refused} {
		u.send(map[string]any{"action": "upload_start", "upload_name": "scan", "files": files})
		if b := u.wait(`"entries"`); bytes.Count(b, []byte(want)) != limit {
			t.Fatalf("message %d: %.300s, want %d times %s", i+1, b, limit, want)
		}
	}
}
