package livetemplate

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/livetemplate/livetemplate/internal/upload"
)

func directHandler(t *testing.T) (*liveHandler, *MemorySessionStore) {
	t.Helper()
	memory := NewMemorySessionStore()
	t.Cleanup(memory.Close)
	return &liveHandler{config: mountConfig{SessionStore: memory}}, memory
}

// giveNumbered gives the session "me" the addresses first to first+count-1.
func giveNumbered(ctx context.Context, h *liveHandler, first, count int) error {
	return h.keepDirect(ctx, "me", "page", numbered(first, count))
}

func numbered(first, count int) *upload.UploadStartResponse {
	response := &upload.UploadStartResponse{UploadName: "doc"}
	for i := range count {
		response.Entries = append(response.Entries, upload.UploadEntryInfo{
			EntryID: "id", ClientName: "a.txt", External: &upload.ExternalUploadMeta{URL: fmt.Sprint("https://b.example/", first+i)},
		})
	}
	return response
}

func TestDirectAddressesHaveALimit(t *testing.T) {
	h, memory := directHandler(t)
	give := func(first, count int) error { return giveNumbered(t.Context(), h, first, count) }
	known := func(i int) bool {
		file, err := h.directUpload(t.Context(), directFileKey("me", "page", "doc", fmt.Sprint("https://b.example/", i), "a.txt"))
		if err != nil {
			t.Fatal(err)
		}
		return file.ID != ""
	}

	for i := range 3 {
		if err := give(i, 1); err != nil {
			t.Fatal(err)
		}
	}
	if err := give(1, 1); err != nil { // again, so 0 and 2 are the oldest
		t.Fatal(err)
	}
	if err := give(10, maxDirectFiles-1); err != nil {
		t.Fatal(err)
	}
	if known(0) || known(2) || !known(1) || !known(10) || !known(10+maxDirectFiles-2) {
		t.Error("the limit must remove the oldest addresses, and keep the newest")
	}
	if n := len(memory.groups); n != maxDirectFiles+1 {
		t.Errorf("%d values in the store, want %d files and their list", n, maxDirectFiles)
	}
	if err := give(5000, maxDirectFiles+1); err == nil || !known(1) {
		t.Errorf("a start with too many files: %v", err)
	}
	if err := give(1, 1); err != nil || !known(10) {
		t.Errorf("an address that the list has takes a second place: %v", err)
	}
	if got := memory.List(t.Context()); len(got) != 0 {
		t.Errorf("List gives the addresses as sessions: %v", got)
	}
}

// A start does not get slow because the session has many addresses.
func TestDirectListIsNotParsed(t *testing.T) {
	keys := func(first, count int) (keys []string) {
		for i := range count {
			keys = append(keys, directKey(fmt.Sprint(first+i)))
		}
		return keys
	}
	list, old := addDirectKeys(nil, keys(0, maxDirectFiles))
	if len(old) != 0 || !json.Valid(list) {
		t.Fatalf("%d old keys, and the list is %.60s", len(old), list)
	}
	added := keys(5000, 2)
	if n := testing.AllocsPerRun(10, func() { addDirectKeys(list, added) }); n > 20 {
		t.Errorf("%.0f allocations for 2 files in a session with %d", n, maxDirectFiles)
	}
	after, old := addDirectKeys(list, added)
	if len(old) != 2 || len(after) != len(list) || strings.Contains(string(after), strings.TrimPrefix(old[0], directPrefix)) {
		t.Errorf("the old keys %v, and %d bytes, want %d", old, len(after), len(list))
	}
	for _, record := range []string{`{}`, `"abc"`, `["` + strings.Repeat("a", directHashSize-2) + `"]`} {
		if got, old := addDirectKeys([]byte(record), added[:1]); len(got) != directHashSize+2 || len(old) != 0 {
			t.Errorf("after the record %s: %s", record, got)
		}
	}
}

// deafStore needs a long time for each call, and does not look at its context.
type deafStore struct {
	SessionStore
	wait time.Duration
}

func (s deafStore) Get(ctx context.Context, id string) any {
	time.Sleep(s.wait)
	return s.SessionStore.Get(ctx, id)
}

func (s deafStore) Set(ctx context.Context, id string, v any) error {
	time.Sleep(s.wait)
	return s.SessionStore.Set(ctx, id, v)
}

func (s deafStore) Delete(ctx context.Context, id string) {
	time.Sleep(s.wait)
	s.SessionStore.Delete(ctx, id)
}

// Shutdown waits for the addresses of a WebSocket, but a store can ignore the context.
func TestSlowStoreDoesNotHoldTheServer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const wait = 12 * time.Second
		memory := NewMemorySessionStore()
		defer memory.Close()
		h := &liveHandler{config: mountConfig{SessionStore: deafStore{memory, wait}}}
		for _, files := range []int{1, 2, 3, 10} { // the time ends in a different call for each
			start := time.Now()
			h.keepDirectLater(t.Context(), "me", "page", numbered(0, files))
			h.shutdownWg.Wait()
			if took := time.Since(start); took > directWriteTime+wait {
				t.Errorf("a start with %d files took %s, want at most %s and one call", files, took, directWriteTime)
			}
		}

		if err := giveNumbered(t.Context(), &liveHandler{config: mountConfig{SessionStore: memory}}, 1, maxDirectFiles); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		if err := h.limitDirect(t.Context(), "me", []string{directKey("a"), directKey("b"), directKey("c"), directKey("d"), directKey("e")}); err != nil {
			t.Error(err)
		}
		if took := time.Since(start); took > 2*wait+directWriteTime+wait {
			t.Errorf("the old addresses took %s", took)
		}
	})
}

// The new addresses are safe before the old ones go, so a slow Delete refuses no upload.
func TestSlowDeleteRefusesNoUpload(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		memory := NewMemorySessionStore()
		defer memory.Close()
		logged := captureSlog(t)
		store := &slowDeleteStore{SessionStore: memory, during: func() { time.Sleep(directWriteTime + time.Second) }}
		h := &liveHandler{config: mountConfig{SessionStore: store}}
		if err := giveNumbered(t.Context(), h, 0, maxDirectFiles); err != nil {
			t.Fatal(err)
		}
		if err := giveNumbered(t.Context(), h, 5000, 2); err != nil {
			t.Fatal(err)
		}
		for i := range 2 {
			key := directFileKey("me", "page", "doc", fmt.Sprint("https://b.example/", 5000+i), "a.txt")
			if file, err := h.directUpload(t.Context(), key); err != nil || file.ID == "" {
				t.Errorf("the new address %d is not in the store: %v", i, err)
			}
		}
		if !strings.Contains(logged.String(), "old addresses") {
			t.Errorf("the log does not name the problem: %s", logged.String())
		}
	})
}

// slowDeleteStore runs during once, while the first Delete is in work.
type slowDeleteStore struct {
	SessionStore
	once   atomic.Bool
	during func()
}

func (s *slowDeleteStore) Delete(ctx context.Context, id string) {
	if s.once.CompareAndSwap(false, true) {
		s.during()
	}
	if ctx.Err() == nil {
		s.SessionStore.Delete(ctx, id)
	}
}

// Sessions share the locks, so nobody waits while the store removes old addresses.
func TestNoUploadWaitsForOldAddresses(t *testing.T) {
	h, memory := directHandler(t)
	store := &slowDeleteStore{SessionStore: memory}
	h.config.SessionStore = store
	if err := giveNumbered(t.Context(), h, 0, maxDirectFiles); err != nil {
		t.Fatal(err)
	}
	ctx, leave := context.WithCancel(t.Context())
	other := make(chan error, 1)
	store.during = func() {
		leave() // the browser is gone, but the old addresses still go
		go func() { other <- giveNumbered(t.Context(), h, 5000, 1) }()
		select {
		case err := <-other:
			other <- err
		case <-time.After(5 * time.Second):
			t.Error("a start with the same lock waits for the Delete of the store")
		}
	}
	if err := giveNumbered(ctx, h, 2000, 10); err != nil {
		t.Fatal(err)
	}
	if err := <-other; err != nil {
		t.Fatal(err)
	}
	if n := len(memory.groups); n != maxDirectFiles+1 {
		t.Errorf("%d values in the store, want %d files and their list", n, maxDirectFiles)
	}
}

// A store that does not answer must not collect the starts of all connections.
func TestStartsThatWaitForTheStoreHaveALimit(t *testing.T) {
	h, memory := directHandler(t)
	logged := captureSlog(t)
	h.directWriters.Store(maxDirectWriters)
	h.keepDirectLater(t.Context(), "me", "page", numbered(0, 1))
	h.shutdownWg.Wait()
	if len(memory.groups) != 0 || !strings.Contains(logged.String(), "too many uploads wait") {
		t.Errorf("%d values in the store. The log: %s", len(memory.groups), logged.String())
	}
	h.directWriters.Add(-1)
	h.keepDirectLater(t.Context(), "me", "page", numbered(0, 1))
	h.shutdownWg.Wait()
	if len(memory.groups) != 2 || h.directWriters.Load() != maxDirectWriters-1 {
		t.Errorf("%d values in the store, want the file and its list. %d starts wait", len(memory.groups), h.directWriters.Load())
	}
}

// What the browser chooses must not fill the store.
func TestDirectUploadIsSmallInTheStore(t *testing.T) {
	memory := NewMemorySessionStore()
	t.Cleanup(memory.Close)
	url := addressServer(t, WithSessionStore(memory)).URL
	p := newPerson(t, url)
	name := strings.Repeat("n", 900<<10)
	address := p.start(url, name)[0].External.URL
	size := 0
	for key, value := range memory.groups {
		if b, ok := value.([]byte); ok && strings.HasPrefix(key, directPrefix) {
			size += len(key) + len(b)
		}
	}
	if size == 0 || size > 500 {
		t.Errorf("one file takes %d bytes", size)
	}
	complete := fmt.Sprintf(`{"action":"upload_complete","upload_name":"doc","entries":[{"client_name":%q,"type":"","size":5,"ref":%q}]}`, name, address)
	if answer := p.post(url, "complete", complete); !strings.Contains(answer, "1 files") {
		t.Errorf("the file with a long name: %.200s", answer)
	}

	body := `{"action":"upload_start","upload_name":"doc","files":[{"name":"a.txt","type":"` + strings.Repeat("t", 900<<10) + `","size":5}]}`
	if answer := p.post(url, "start", body); !strings.Contains(answer, `"valid":false`) || !strings.Contains(answer, "the file type is too long") {
		t.Errorf("a type of 900 KiB: %.200s", answer)
	}
}

func TestDirectAddressEnds(t *testing.T) {
	h, memory := directHandler(t)
	for age, want := range map[time.Duration]string{time.Minute: "", -time.Minute: "id"} {
		record, _ := json.Marshal(directUpload{ID: "id", Until: time.Now().Add(-age).Unix()})
		if err := memory.Set(t.Context(), "key", record); err != nil {
			t.Fatal(err)
		}
		if file, err := h.directUpload(t.Context(), "key"); err != nil || file.ID != want {
			t.Errorf("%s after its end: %+v %v", age, file, err)
		}
	}
}

// The state of a session whose name is a key gives no address, and does not stop the
// uploads.
func TestStateIsNoDirectAddress(t *testing.T) {
	h, memory := directHandler(t)
	key := directFileKey("me", "page", "doc", "https://b.example/0", "a.txt")
	for _, k := range []string{key, directKey("me")} {
		if err := memory.Set(t.Context(), k, []byte(`{"ID":"x","Type":"y","Until":99999999999}`)); err != nil {
			t.Fatal(err)
		}
	}
	if file, _ := h.directUpload(t.Context(), key); file.ID != "" {
		t.Errorf("got %+v", file)
	}
	if err := giveNumbered(t.Context(), h, 0, 1); err != nil {
		t.Error(err)
	}
	if file, err := h.directUpload(t.Context(), key); file.ID != "id" {
		t.Errorf("got %+v %v", file, err)
	}
}

// A storage that takes a form with POST has one address for all files.
func TestDirectUploadsWithOneAddress(t *testing.T) {
	url := addressServer(t, WithUpload("doc", UploadConfig{Mode: UploadModeDirect, External: &mockPresigner{meta: UploadMeta{Uploader: "s3", URL: "https://bucket.example/"}}})).URL
	p := newPerson(t, url)
	p.start(url, "a.txt", "b.txt", "b.txt")
	file := func(name string) string {
		return fmt.Sprintf(`{"client_name":%q,"type":"","size":5,"ref":"https://bucket.example/"}`, name)
	}
	complete := func(files ...string) string {
		return plain(p.post(url, "complete", `{"action":"upload_complete","upload_name":"doc","entries":[`+strings.Join(files, ",")+`]}`))
	}
	for _, name := range []string{"a.txt", "b.txt", "b.txt"} {
		if answer := complete(file(name)); !strings.Contains(answer, "1 files [doc "+name+" ") {
			t.Errorf("want %s: %s", name, answer)
		}
	}
	if answer := complete(file("a.txt"), file("b.txt"), file("b.txt")); !strings.Contains(answer, `"success":true`) || !strings.Contains(answer, "3 files") {
		t.Errorf("want three files: %s", answer)
	}
	if answer := complete(file("c.txt")); !strings.Contains(answer, refusedAddress) {
		t.Errorf("no start named c.txt: %s", answer)
	}
}

// One message can name many files that the server does not know.
func TestDirectUploadRefusesManyFilesOnce(t *testing.T) {
	logged := captureSlog(t)
	url := addressServer(t).URL
	p := newPerson(t, url)
	complete := func(count int, more ...string) string {
		files := slices.Repeat([]string{`{"client_name":"a","ref":"https://evil.example/x"}`}, count)
		return p.post(url, "complete", `{"action":"upload_complete","upload_name":"doc","entries":[`+strings.Join(append(files, more...), ",")+`]}`)
	}
	address := p.docAddress(url)
	answer := plain(complete(900, fmt.Sprintf(`{"client_name":"a.txt","size":5,"ref":%q}`, address)))
	if !strings.Contains(answer, "1 files [doc a.txt application/octet-stream 5 "+address+"]") || strings.Count(answer, refusedAddress) != 3 {
		t.Errorf("want the known file and one error: %.500s", answer)
	}
	if n := strings.Count(logged.String(), "level=WARN"); n != 1 || !strings.Contains(logged.String(), "files=900") {
		t.Errorf("%d warnings, want one with the count: %.500s", n, logged.String())
	}
	if answer := complete(maxDirectFiles + 1); !strings.Contains(answer, "too many files") {
		t.Errorf("more files than the server keeps: %.300s", answer)
	}
}

// laggingStore is the store as a second server sees it: what others wrote at the same
// moment comes too late.
type laggingStore struct {
	SessionStore
	own map[string]bool
}

func (s laggingStore) Get(ctx context.Context, id string) any {
	if strings.HasPrefix(id, directPrefix) && !s.own[id] {
		return nil
	}
	return s.SessionStore.Get(ctx, id)
}

func (s laggingStore) Set(ctx context.Context, id string, v any) error {
	s.own[id] = true
	return s.SessionStore.Set(ctx, id, v)
}

func TestDirectUploadsOnTwoServersAtTheSameMoment(t *testing.T) {
	memory := NewMemorySessionStore()
	t.Cleanup(memory.Close)
	first := addressServer(t, WithSessionStore(memory)).URL
	second := addressServer(t, WithSessionStore(laggingStore{memory, map[string]bool{}})).URL
	p := newPerson(t, first)
	for _, address := range []string{p.docAddress(first), p.docAddress(second)} {
		wantAccepted(t, p.complete(first, "doc", address), address)
	}
}

// A stored address cannot come back as something else.
func TestDirectKeysDiffer(t *testing.T) {
	seen := map[string]bool{}
	for _, key := range []string{
		directKey("me"), directFileKey("me", "p", "doc", "x", "a"), directFileKey("me2", "p", "doc", "x", "a"), directFileKey("me", "p2", "doc", "x", "a"),
		directFileKey("me", "p", "doc2", "x", "a"), directFileKey("me", "p", "doc", "x2", "a"), directFileKey("me", "p", "doc", "x", "a2"),
		directFileKey("me", "p", "docx", "", "a"), directFileKey("me", "p", `doc" "x`, "", "a"), directFileKey("me", "p", "doc", "", `x" "a`),
	} {
		if seen[key] || !strings.HasPrefix(key, directPrefix) {
			t.Errorf("not a key of its own: %s", key)
		}
		seen[key] = true
	}
}

// The start of so many files gives no address, because the server cannot keep them all.
func TestDirectStartHasALimitOverHTTP(t *testing.T) {
	for count, status := range map[int]int{maxDirectFiles: http.StatusOK, maxDirectFiles + 1: http.StatusBadRequest} {
		var given atomic.Int64
		url := addressServer(t, WithUpload("doc", UploadConfig{Mode: UploadModeDirect, External: presignFunc(func(*UploadEntry) (UploadMeta, error) {
			return UploadMeta{URL: fmt.Sprint("https://b.example/", given.Add(1))}, nil
		})})).URL
		files := strings.Join(slices.Repeat([]string{`{"name":"a","type":"","size":1}`}, count), ",")
		resp := postUpload(t, url, "start", `{"action":"upload_start","upload_name":"doc","files":[`+files+`]}`, newPerson(t, url).cookies)
		answer, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != status {
			t.Errorf("%d files: status %d, want %d", count, resp.StatusCode, status)
		}
		// refused before the presigner makes an address for each file
		want := count
		if status != http.StatusOK {
			want = 0
		}
		if n, valid := given.Load(), strings.Count(string(answer), `"valid":true`); n != int64(want) || valid != want {
			t.Errorf("%d files: the presigner made %d addresses, and the browser got %d, want %d: %.300s", count, n, valid, want, answer)
		}
		if refused := strings.Contains(string(answer), "too many files"); refused != (want == 0) {
			t.Errorf("%d files: %.300s", count, answer)
		}
	}
}
