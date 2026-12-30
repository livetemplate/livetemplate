package livetemplate

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	"github.com/livetemplate/livetemplate/internal/upload"
	"github.com/livetemplate/livetemplate/pubsub"
)

func newSecret() []byte {
	secret := make([]byte, secretSize)
	_, _ = rand.Read(secret)
	return secret
}

// inOtherProcess is addressServer in a process of its own.
func inOtherProcess(t *testing.T, opts ...Option) *httptest.Server {
	t.Helper()
	mine := ownSecret
	defer func() { ownSecret = mine }()
	ownSecret = newSecret()
	srv := addressServer(t, opts...)
	srv.Config.Handler.(*liveHandler).uploadKeys.all()
	return srv
}

// sharedOver connects one server with the others.
func sharedOver(t *testing.T, mr *miniredis.Miniredis) *pubsub.RedisBroadcaster {
	client := redis.NewClient(&redis.Options{Addr: mr.Addr(), DialTimeout: 200 * time.Millisecond, MaxRetries: -1})
	b := pubsub.NewRedisBroadcaster(client)
	t.Cleanup(func() { _ = b.Close(); _ = client.Close() })
	return b
}

func TestSealedOnOtherServer(t *testing.T) {
	mr := miniredis.RunT(t)
	first := inOtherProcess(t, WithPubSubBroadcaster(sharedOver(t, mr))).URL
	second := inOtherProcess(t, WithPubSubBroadcaster(sharedOver(t, mr))).URL
	p := newPerson(t, first)
	file := p.docFile(first)
	wantAccepted(t, p.complete(second, "doc", file), file)

	logged := captureSlog(t)
	wantRefused(t, p.complete(inOtherProcess(t).URL, "doc", file))
	if !strings.Contains(logged.String(), "WithPubSubBroadcaster") {
		t.Errorf("the log does not say what several servers need: %s", logged.String())
	}

	u := connectUploader(t, "ws"+strings.TrimPrefix(first, "http")+"/", "")
	ofSocket := u.startDoc()
	wantRefused(t, p.complete(second, "doc", ofSocket)) // a different session
	restarted := inOtherProcess(t, WithPubSubBroadcaster(sharedOver(t, mr))).URL
	wantAccepted(t, p.complete(restarted, "doc", file), file)
}

// Only an app with a Direct upload has a secret in its Redis.
func TestSecretOnlyForDirectUploads(t *testing.T) {
	for name, want := range map[string]bool{"volume": false, "direct": true} {
		config := UploadConfig{}
		if want {
			config = UploadConfig{Mode: UploadModeDirect, External: uniqueAddress{}}
		}
		mr := miniredis.RunT(t)
		tmpl := Must(New("one", WithParseText(`<p></p>`), WithPubSubBroadcaster(sharedOver(t, mr)), WithUpload("doc", config)))
		tmpl.Handle(addressController{}, AsState(&addressState{}))
		if got := len(mr.Keys()) == 1; got != want {
			t.Errorf("%s: Redis has the keys %v", name, mr.Keys())
		}
	}
}

func TestSealedForged(t *testing.T) {
	logged := captureSlog(t)
	url := addressServer(t).URL
	p := newPerson(t, url)
	file := p.docFile(url)
	raw, err := base64.RawURLEncoding.DecodeString(file.Sealed)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "bucket") || strings.Contains(string(raw), "a.txt") {
		t.Error("the browser can read the file")
	}
	if again := p.docFile(url); again.Sealed == file.Sealed {
		t.Error("two starts give one text")
	}
	var forged []givenFile
	add := func(text string) { forged = append(forged, givenFile{Sealed: text}) }
	for i := range raw {
		change, _ := rand.Int(rand.Reader, big.NewInt(255))
		bad := slices.Clone(raw)
		bad[i] ^= byte(1 + change.Int64())
		add(base64.RawURLEncoding.EncodeToString(bad))
	}
	good := file.Sealed
	for _, bad := range []string{"", "x", good[:20], good + "AAAA", good[:len(good)-4], good + good, strings.Repeat("A", 100000), "é"} {
		add(bad)
	}
	wantRefused(t, p.complete(url, "doc", forged...))
	for _, f := range forged[len(raw):] {
		wantRefused(t, p.complete(url, "doc", f))
	}
	for _, end := range []string{`\x"}]}`, `","size":"x`, ``, `"}]}}`} {
		answer := p.post(url, "complete", `{"action":"upload_complete","upload_name":"doc","entries":[{"client_name":"a.txt","sealed":"`+good+end)
		if strings.Contains(answer, good[len(good)-8:]) || strings.Contains(answer, good[:8]) {
			t.Errorf("the error has the text of the browser: %.500s", answer)
		}
	}
	wantAccepted(t, p.complete(url, "doc", file), file)
	for _, private := range []string{good[:8], good[len(good)-8:], file.External.URL, string(ownSecret), fmt.Sprintf("%x", ownSecret), base64.RawStdEncoding.EncodeToString(ownSecret), fmt.Sprintf("%d", ownSecret)} {
		if log := logged.String(); strings.Contains(log, private) {
			t.Errorf("the log has the file or the secret: %.1000s", log)
		}
	}
}

func sealedIn(k *keyRing, scope uploadScope, id string) upload.CompletedEntryMeta {
	return upload.CompletedEntryMeta{Sealed: sealedFile{ID: id}.seal(scope.box(k.all()[0]))}
}

func (k *keyRing) opens(t *testing.T, scope uploadScope, e upload.CompletedEntryMeta) bool {
	return k.open(t.Context(), scope, []upload.CompletedEntryMeta{e})[0] != nil
}

func TestSealedScope(t *testing.T) {
	k, scope := &keyRing{}, uploadScope{"group", "user", "page", "/a", "doc"}
	file := sealedIn(k, scope, "1")
	if !k.opens(t, scope, file) {
		t.Fatal("its own scope does not open it")
	}
	for _, other := range []uploadScope{
		{"group2", "user", "page", "/a", "doc"}, {"group", "", "page", "/a", "doc"}, {"group", "user2", "page", "/a", "doc"},
		{"group", "user", "page2", "/a", "doc"}, {"group", "user", "page", "/b", "doc"}, {"group", "user", "page", "/a", "doc2"},
		{"groupuser", "", "page", "/a", "doc"}, {"", "groupuser", "page", "/a", "doc"}, {"group", "user", "page/a", "", "doc"}, {"group", "user", "page", "/ado", "c"},
	} {
		if k.opens(t, other, file) {
			t.Errorf("%+v opens it", other)
		}
	}
	zero := sealedIn(k, uploadScope{groupID: "a\x00b", userID: "c"}, "1")
	if k.opens(t, uploadScope{groupID: "a", userID: "b\x00c"}, zero) {
		t.Error("the parts of a scope are not separate")
	}
	if (&keyRing{secrets: [][]byte{newSecret()}}).opens(t, scope, file) {
		t.Error("a different secret opens it")
	}
}

func TestSealedForItsUser(t *testing.T) {
	h := addressServer(t, WithAuthenticator(userAuth{})).Config.Handler
	as := func(user, phase, body string) string {
		r := httptest.NewRequest("POST", "/", strings.NewReader(body))
		r.Header = http.Header{"X-User": {user}, "X-Group": {"team"}, "Content-Type": {"application/json"}, "Accept": {"application/json"}, "X-Lvt-Upload": {phase}}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Body.String()
	}
	var file givenFile
	var reply = struct{ Entries []*givenFile }{[]*givenFile{&file}}
	answer := as("ann", "start", `{"action":"upload_start","upload_name":"doc","files":[{"name":"a.txt","type":"application/octet-stream","size":5}]}`)
	if err := json.Unmarshal([]byte(answer), &reply); err != nil {
		t.Fatal(err)
	}
	end := fmt.Sprintf(`{"action":"upload_complete","upload_name":"doc","entries":[{"client_name":"a.txt","sealed":%q}]}`, file.Sealed)
	wantRefused(t, as("bob", "complete", end))
	wantRefused(t, as("", "complete", end))
	wantAccepted(t, as("ann", "complete", end), file)
}

func TestSealedEnds(t *testing.T) {
	h := addressServer(t).Config.Handler.(*liveHandler)
	r := httptest.NewRequest("POST", "/", nil)
	for age, want := range map[time.Duration]bool{directLifetime + time.Second: false, directLifetime - time.Minute: true, 0: true, -time.Minute: true} {
		start := &upload.UploadStartResponse{UploadName: "doc", Entries: []upload.UploadEntryInfo{{EntryID: "1", External: &upload.ExternalUploadMeta{URL: "x"}}}}
		h.sealDirect(r, "group", "", time.Now().Add(-age), start)
		files, err := h.openDirect(r, "group", "", &upload.UploadCompleteHTTPMessage{UploadName: "doc", Entries: []upload.CompletedEntryMeta{{Sealed: start.Entries[0].Sealed}}})
		if err != nil || (files[0] != nil) != want {
			t.Errorf("after %s: %v %v", age, files[0], err)
		}
	}
}

// ringOn is the ring of a server of its own.
func ringOn(sharer pubsub.KeySharer) *keyRing {
	return &keyRing{sharer: sharer, secrets: [][]byte{newSecret()}}
}

// later lets the ring ask again.
func (k *keyRing) later() {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.asked = k.asked.Add(-askAgain)
}

// Redis is away at the start of a server, comes back, loses the secret, and gets it again.
func TestSealedSecretComesBack(t *testing.T) {
	mr := miniredis.RunT(t)
	scope := uploadScope{"g", "", "p", "/", "doc"}
	mr.SetError("away")
	a := ringOn(sharedOver(t, mr))
	a.wait(t.Context())
	early := sealedIn(a, scope, "early")
	mr.SetError("")
	b := ringOn(sharedOver(t, mr))
	b.wait(t.Context())
	a.later()
	a.wait(t.Context())
	if !a.opens(t, scope, early) {
		t.Error("the server cannot open its own file from before the shared secret")
	}
	second := sealedIn(a, scope, "second")
	if !b.opens(t, scope, second) {
		t.Error("b does not open the file of a")
	}

	mr.FlushAll()
	c := ringOn(sharedOver(t, mr)) // its own secret becomes the shared one
	c.wait(t.Context())
	if c.opens(t, scope, second) {
		t.Fatal("the test shows nothing")
	}
	for _, k := range []*keyRing{a, b} {
		k.later()
		k.wait(t.Context())
	}
	third := sealedIn(a, scope, "third")
	if !b.opens(t, scope, third) || !c.opens(t, scope, third) || !b.opens(t, scope, second) || !a.opens(t, scope, early) {
		t.Error("a file is lost after Redis lost the secret")
	}
}

// A server that started while Redis was away gets only ends. All at once ask for the secret.
func TestSealedServerThatOnlyOpens(t *testing.T) {
	mr := miniredis.RunT(t)
	scope := uploadScope{"g", "", "p", "/", "doc"}
	mr.SetError("away")
	opens := ringOn(sharedOver(t, mr))
	opens.wait(t.Context())
	mr.SetError("")
	seals := ringOn(sharedOver(t, mr))
	seals.wait(t.Context())
	file := sealedIn(seals, scope, "1")
	if opens.opens(t, scope, file) {
		t.Fatal("the test shows nothing")
	}
	opens.later()
	var ends sync.WaitGroup
	for range 20 {
		ends.Go(func() {
			if !opens.opens(t, scope, file) {
				t.Error("an end does not wait for the shared secret")
			}
		})
	}
	ends.Wait()

	opens.later()
	before := mr.CommandCount()
	for range 1000 {
		opens.opens(t, scope, upload.CompletedEntryMeta{Sealed: "AAAA"})
	}
	if n := mr.CommandCount() - before; n > 2 {
		t.Errorf("forged texts made %d calls to Redis", n)
	}
}

// changingSharer gives a secret for each question.
type changingSharer struct {
	secrets [][]byte
	asked   int
}

func (s *changingSharer) SharedKey(context.Context, []byte) ([]byte, error) {
	s.asked++
	return s.secrets[s.asked-1], nil
}

func TestOldSecretsStay(t *testing.T) {
	x, y, z, w := newSecret(), newSecret(), newSecret(), newSecret()
	k := &keyRing{sharer: &changingSharer{secrets: [][]byte{x, y, x, z, w}}, secrets: [][]byte{newSecret()}}
	own := k.secrets[0]
	for i, want := range [][][]byte{{x, own}, {y, x, own}, {x, y, own}, {z, x, y}, {w, z, x}} {
		k.wait(t.Context())
		k.later()
		if !slices.EqualFunc(k.all(), want, slices.Equal) {
			t.Errorf("after answer %d, the ring has %d secrets in a wrong order", i, len(k.all()))
		}
	}
}

type sharerFunc func(context.Context, []byte) ([]byte, error)

func (f sharerFunc) SharedKey(ctx context.Context, mine []byte) ([]byte, error) { return f(ctx, mine) }

func TestBadSharer(t *testing.T) {
	scope := uploadScope{field: "doc"}
	for name, answer := range map[string]sharerFunc{
		"panic": func(context.Context, []byte) ([]byte, error) { panic("app") },
		"short": func(context.Context, []byte) ([]byte, error) { return []byte("short"), nil },
		"error": func(context.Context, []byte) ([]byte, error) { return nil, errors.New("no") },
		"empty": func(context.Context, []byte) ([]byte, error) { return nil, nil },
		"takes mine": func(_ context.Context, mine []byte) ([]byte, error) {
			clear(mine)
			return nil, errors.New("no")
		},
		"never answers": func(context.Context, []byte) ([]byte, error) { select {} },
	} {
		t.Run(name, func(t *testing.T) {
			logged := captureSlog(t)
			k := ringOn(answer)
			mine := slices.Clone(k.secrets[0])
			start := time.Now()
			k.wait(t.Context())
			if took := time.Since(start); took > askWait+time.Second {
				t.Errorf("a server waits %s", took)
			}
			if !k.opens(t, scope, sealedIn(k, scope, "1")) || !slices.Equal(k.all()[0], mine) {
				t.Error("the server cannot open its own files")
			}
			if log := logged.String(); name != "never answers" && log == "" || strings.Contains(log, base64.StdEncoding.EncodeToString(mine)) {
				t.Errorf("the log: %s", log)
			}
		})
	}
}

// A Redis that does not answer holds a request for a short time, and one question at a time.
func TestSlowSharer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		asked := 0
		k := ringOn(sharerFunc(func(context.Context, []byte) ([]byte, error) {
			asked++
			time.Sleep(25 * time.Second)
			return nil, errors.New("too late")
		}))
		start := time.Now()
		for range 100 {
			k.opens(t, uploadScope{}, upload.CompletedEntryMeta{Sealed: "AAAA"})
		}
		synctest.Wait()
		if took := time.Since(start); took != askWait || asked != 1 {
			t.Errorf("100 ends took %s and asked %d times, want %s and one time", took, asked, askWait)
		}
		ctx, leave := context.WithCancel(t.Context())
		leave()
		time.Sleep(time.Minute)
		start = time.Now()
		k.wait(ctx)
		k.mu.Lock()
		waits := k.waits
		k.mu.Unlock()
		if time.Since(start) != 0 || !waits {
			t.Error("a request that is over still waits")
		}
		time.Sleep(time.Minute) // synctest wants no goroutine at the end
	})
}

// An app can read the end of an upload after the sign-out of a different tab.
func TestSealedAfterEndSession(t *testing.T) {
	s := newEndServer(t, nil)
	h, r := s.h, httptest.NewRequest("POST", "/", nil)
	open := func(started time.Time) bool {
		start := &upload.UploadStartResponse{UploadName: "direct", Entries: []upload.UploadEntryInfo{{EntryID: "1", External: &upload.ExternalUploadMeta{URL: "x"}}}}
		h.sealDirect(r, "g1", "", started, start)
		files, _ := h.openDirect(r, "g1", "", &upload.UploadCompleteHTTPMessage{UploadName: "direct", Entries: []upload.CompletedEntryMeta{{Sealed: start.Entries[0].Sealed}}})
		return files[0] != nil
	}
	before := time.Now()
	if !open(before) {
		t.Fatal("a file without a sign-out")
	}
	if _, err := (coreStore{h.config.SessionStore}).end(t.Context(), "g1"); err != nil {
		t.Fatal(err)
	}
	if open(before) || !open(time.Now()) {
		t.Error("a file of before the sign-out must not open, and one after it must")
	}
}

// Core refuses a file if it cannot know that nobody signed out.
func TestSealedWithoutTheMark(t *testing.T) {
	memory := NewMemorySessionStore()
	t.Cleanup(memory.Close)
	logged := captureSlog(t)
	url := addressServer(t, WithSessionStore(markStore{memory, func(context.Context) error { panic("no connection") }})).URL
	p := newPerson(t, url)
	wantRefused(t, p.complete(url, "doc", p.docFile(url)))
	if n := strings.Count(logged.String(), "level=ERROR"); n != 1 || strings.Contains(logged.String(), "level=WARN") {
		t.Errorf("the log must have the panic one time: %s", logged.String())
	}
}

// What the browser chooses can be long.
func TestDirectUploadWithLongNames(t *testing.T) {
	url := addressServer(t).URL
	p := newPerson(t, url)
	name := strings.Repeat("\U0001F600", 255)
	if answer := p.complete(url, "doc", p.start(url, name)[0]); !strings.Contains(answer, "1 files") {
		t.Errorf("the file with a long name: %.200s", answer)
	}
	body := `{"action":"upload_start","upload_name":"doc","files":[{"name":"a.txt","type":"` + strings.Repeat("t", 900<<10) + `","size":5}]}`
	if answer := p.post(url, "start", body); !strings.Contains(answer, `"valid":false`) || !strings.Contains(answer, "the file type is too long") {
		t.Errorf("a type of 900 KiB: %.200s", answer)
	}
}

// A storage that takes a form with POST has one address for all files.
func TestDirectUploadsWithOneAddress(t *testing.T) {
	url := addressServer(t, WithUpload("doc", UploadConfig{Mode: UploadModeDirect, External: &mockPresigner{meta: UploadMeta{Uploader: "s3", URL: "https://bucket.example/"}}})).URL
	p := newPerson(t, url)
	names := []string{"a.txt", "b.txt", "b.txt"}
	files := p.start(url, names...)
	for i, name := range names {
		if answer := plain(p.complete(url, "doc", files[i])); !strings.Contains(answer, "1 files [doc "+name+" ") {
			t.Errorf("want %s: %s", name, answer)
		}
	}
	if answer := p.complete(url, "doc", files...); !strings.Contains(answer, `"success":true`) || !strings.Contains(answer, "3 files") {
		t.Errorf("want three files: %s", answer)
	}
}

// One message can have many files that the server does not know.
func TestDirectUploadRefusesManyFilesOnce(t *testing.T) {
	logged := captureSlog(t)
	url := addressServer(t).URL
	p := newPerson(t, url)
	unknown := slices.Repeat([]givenFile{{Sealed: "x"}}, 900)
	file := p.docFile(url)
	answer := p.complete(url, "doc", append(unknown, file)...)
	wantAccepted(t, answer, file)
	if !strings.Contains(answer, "1 files") || strings.Count(answer, refusedAddress) != 3 {
		t.Errorf("want the known file and one error: %.500s", answer)
	}
	if n := strings.Count(logged.String(), "level=WARN"); n != 1 || !strings.Contains(logged.String(), "files=900") {
		t.Errorf("%d warnings, want one with the count: %.500s", n, logged.String())
	}
	if answer := p.complete(url, "doc", slices.Repeat(unknown[:1], maxDirectFiles+1)...); !strings.Contains(answer, "too many files") {
		t.Errorf("more files than one message can have: %.300s", answer)
	}
}

// Two tabs upload at the same moment on two servers, and no file gets lost.
func TestDirectUploadsAtTheSameMoment(t *testing.T) {
	mr := miniredis.RunT(t)
	servers := []string{inOtherProcess(t, WithPubSubBroadcaster(sharedOver(t, mr))).URL, inOtherProcess(t, WithPubSubBroadcaster(sharedOver(t, mr))).URL}
	p := newPerson(t, servers[0])
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Go(func() {
			file := p.docFile(servers[i%2])
			wantAccepted(t, p.complete(servers[(i+i/2)%2], "doc", file), file)
		})
	}
	wg.Wait()
}
