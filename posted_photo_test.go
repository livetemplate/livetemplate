package livetemplate

import (
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

type photoRow struct{ Name, Photo, Done string }

type photoState struct {
	N    int
	Tick int
	Rows []photoRow
	Refs []*photoRow
	One  *photoRow
	Seen map[string]string
	File string
	Own  []string
	Open string
	Saw  string
	Hub  map[string]int
}

// The texts have N, so a click that counts it shows the data that the server has.
func (s photoState) RowsText() string { return fmt.Sprint("rows", s.N, "=", s.Rows, ";") }
func (s photoState) SeenText() string { return fmt.Sprint("seen", s.N, "=", s.Seen, ";") }
func (s photoState) FileText() string {
	return fmt.Sprint("file", s.N, "=", s.File, " of ", s.Open, s.Own, ";")
}
func (s photoState) OwnText() string {
	return fmt.Sprint("own", s.N, "=", s.Own, s.Tick, ";saw", s.N, "=", s.Saw, ";")
}
func (s photoState) OneText() string {
	if s.One == nil {
		return ""
	}
	return fmt.Sprint("one", s.N, "=", *s.One, ";")
}

func (s photoState) RefsText() string {
	all := fmt.Sprint("refs", s.N, "=")
	for _, row := range s.Refs {
		all += fmt.Sprint(*row)
	}
	return all + ";"
}

const photoPage = `<p>{{.RowsText}}</p><p>{{.RefsText}}</p><p>{{.OneText}}</p><p>{{.SeenText}}</p><p>{{.FileText}}</p><p>{{.OwnText}}</p>`

// photoController is an app whose form adds a photo to the first row.
type photoController struct {
	change   string        // how the form changes its data
	mount    string        // "always" loads the rows, "once" keeps rows that are there, "never" loads nothing
	click    string        // what the slow click does with the second row
	commits  time.Duration // the store has the photo so long after the method, when the request ends
	failures int           // of the next runs of Mount
	away     string        // Mount redirects in place of a failure, or "with the error"

	mu       sync.Mutex
	db       map[string]photoRow
	later    func()
	hub      map[string]int
	clicks   chan string
	clickEnd chan struct{}
	forms    chan string
	formEnd  chan struct{}
}

func (c *photoController) store(name string, change func(*photoRow)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	row := c.db[name]
	change(&row)
	c.db[name] = row
}

func (c *photoController) commit() {
	c.mu.Lock()
	later := c.later
	c.later = nil
	c.mu.Unlock()
	if later != nil {
		time.Sleep(c.commits)
		later()
	}
}

func (c *photoController) Mount(s photoState, ctx *Context) (photoState, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s.Hub = c.hub
	if c.failures > 0 {
		c.failures--
		if c.away != "" {
			err := ctx.Redirect("/away", http.StatusSeeOther)
			if c.away == "with the error" {
				err = errors.Join(err, errors.New("the database is busy"))
			}
			return s, err
		}
		return s, fmt.Errorf("the database is busy")
	}
	if c.mount == "never" || c.mount == "once" && s.Rows != nil {
		return s, nil
	}
	s.Rows, s.Refs, s.Seen = nil, nil, map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(c.db)) {
		row := c.db[name]
		s.Rows, s.Refs, s.Seen[name] = append(s.Rows, row), append(s.Refs, &photoRow{row.Name, row.Photo, row.Done}), row.Photo+row.Done
	}
	s.One = &photoRow{s.Rows[0].Name, s.Rows[0].Photo, s.Rows[0].Done}
	return s, nil
}

func (c *photoController) Mine(s photoState, _ *Context) (photoState, error) {
	s.Own, s.File, s.Open = []string{"mine"}, "older", "ann"
	return s, nil
}

func (c *photoController) Touch(s photoState, _ *Context) (photoState, error) {
	s.N++
	return s, nil
}

func (c *photoController) Slow(s photoState, _ *Context) (photoState, error) {
	c.clicks <- "the click"
	<-c.clickEnd
	s.Tick++
	s.Saw = s.Own[0]
	switch c.click {
	case "nothing":
		return s, nil
	case "a copy of the list":
		s.Rows = slices.Clone(s.Rows)
		return s, nil
	case "a new list":
		s.Rows = slices.Clone(s.Rows)
	}
	s.Rows[1].Done, s.Refs[1].Done = "DONE", "DONE"
	s.Seen["bob"] += "DONE"
	c.store("bob", func(row *photoRow) { row.Done = "DONE" })
	return s, nil
}

func (c *photoController) Save(s photoState, _ *Context) (photoState, error) {
	c.forms <- "the form"
	<-c.formEnd
	switch c.change {
	case "the same list":
		s.Rows[0].Photo = "PHOTO"
	case "a new list":
		s.Rows = slices.Clone(s.Rows)
		s.Rows[0].Photo = "PHOTO"
	case "a list of pointers":
		s.Refs[0].Photo = "PHOTO"
	case "a pointer":
		s.One.Photo = "PHOTO"
	case "a map":
		s.Seen["ann"] = "PHOTO"
	case "a list and a map":
		s.Rows[0].Photo, s.Seen["ann"] = "PHOTO", "PHOTO"
	case "the list that is only on the page":
		s.Own[0] = "PHOTO"
	case "a text":
		s.File = "PHOTO of " + s.Open
	}
	save := func() { c.store("ann", func(row *photoRow) { row.Photo = "PHOTO" }) }
	if c.commits == 0 {
		save()
		return s, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.later = save
	return s, nil
}

// photoPlaces says where the page shows the photo.
var photoPlaces = map[string][]string{
	"the same list": {"rows"}, "a new list": {"rows"}, "a list of pointers": {"refs"}, "a pointer": {"one"},
	"a map": {"seen"}, "a list and a map": {"rows", "seen"}, "a text": {"file"},
}

type photoWorld struct {
	c    *photoController
	p    *browserPage
	ws   *tab
	all  string // the messages for the page
	done chan answered
}

func newPhotoWorld(t *testing.T, c *photoController) *photoWorld {
	t.Helper()
	t.Chdir(t.TempDir())
	waitForLoop(t, 10*time.Millisecond)
	c.db = map[string]photoRow{"ann": {Name: "ann"}, "bob": {Name: "bob"}}
	c.clicks, c.clickEnd, c.forms, c.formEnd = make(chan string, 10), make(chan struct{}, 10), make(chan string, 10), make(chan struct{}, 10)
	tmpl, err := New("page", WithParseText(photoPage), WithDevMode(true), WithAuthenticator(headerGroupAuth{}),
		WithUpload("doc", UploadConfig{MaxFileSize: 100_000}))
	if err != nil {
		t.Fatal(err)
	}
	first := &photoState{Own: []string{"first"}}
	if c.mount == "never" {
		first = &photoState{
			Own:  []string{"first"},
			Rows: []photoRow{{Name: "ann"}, {Name: "bob"}}, Refs: []*photoRow{{Name: "ann"}, {Name: "bob"}},
			One: &photoRow{Name: "ann"}, Seen: map[string]string{"bob": ""},
		}
	}
	h := tmpl.Handle(c, AsState(first))
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(rw, r)
		if r.Method == http.MethodPost {
			c.commit()
		}
	}))
	t.Cleanup(srv.Close)
	w := &photoWorld{c: c, p: loadPageOf(t, srv, "/", "g1"), done: make(chan answered, 1)}
	w.ws = w.p.connect(t, "/")
	w.ws.send(t, "mine", nil)
	w.all = asText(w.ws.first) + asText(w.ws.update(t))
	return w
}

// besideAClick sends the form while a click runs, and waits until the page has both.
func (w *photoWorld) besideAClick(t *testing.T, clickFirst bool) {
	t.Helper()
	w.ws.send(t, "slow", nil)
	receive(t, "the click", w.c.clicks)
	go func() { w.done <- w.p.saveFile("save", 7) }()
	receive(t, "the form", w.c.forms)
	if clickFirst {
		w.c.clickEnd <- struct{}{}
		w.all += w.ws.until(t, `"action":"slow"`)
		w.c.formEnd <- struct{}{}
	} else {
		w.c.formEnd <- struct{}{}
		wantStatus(t, "the form", receive(t, "the answer", w.done), http.StatusNoContent)
		w.c.clickEnd <- struct{}{}
	}
	w.all += w.ws.until(t, `"answers":7`)
}

// wantShown looks for texts in the last content of a part of the page. After a click, the page
// shows the data that the server has.
func (w *photoWorld) wantShown(t *testing.T, texts ...string) {
	t.Helper()
	for _, when := range []string{"the page", "the page after a click"} {
		for _, text := range texts {
			part, want, _ := strings.Cut(text, "=")
			found := regexp.MustCompile(part+`\d+=[^;]*`).FindAllString(w.all, -1)
			if len(found) == 0 || !strings.Contains(found[len(found)-1], want) {
				t.Errorf("%s has %q, want %s", when, found, text)
			}
		}
		w.ws.send(t, "touch", nil)
		w.all += asText(w.ws.update(t))
	}
}

// A form with a file adds a photo beside a slow click. The page shows it, however the method
// changes the data, and keeps what the click did.
func TestPhotoBesideAClick(t *testing.T) {
	for _, test := range []struct {
		mount   string
		clicks  []string
		commits time.Duration
	}{
		{"always", []string{"nothing", "the same list", "a new list", "a copy of the list"}, 0},
		{"always", []string{"the same list"}, 20 * time.Millisecond},
		{"once", []string{"nothing"}, 0},
		{"never", []string{"nothing"}, 0},
	} {
		for _, click := range test.clicks {
			for change, places := range photoPlaces {
				for _, clickFirst := range []bool{true, false} {
					t.Run(fmt.Sprintf("Mount loads %s, commit %v/click changes %s, first %v/form changes %s", test.mount, test.commits, click, clickFirst, change), func(t *testing.T) {
						w := newPhotoWorld(t, &photoController{change: change, mount: test.mount, click: click, commits: test.commits})
						w.besideAClick(t, clickFirst)
						want := []string{"own=[mine] 1", "file=[mine]"}
						for _, place := range places {
							want = append(want, place+"=PHOTO")
						}
						if click == "the same list" || click == "a new list" {
							want = append(want, "rows=DONE", "refs=DONE", "seen=DONE")
						}
						if change == "a text" { // the method sees the plain fields of the page
							want = append(want, "file=PHOTO of ann of ann[mine]")
						}
						w.wantShown(t, want...)
					})
				}
			}
		}
	}
}

// The click and the form run at the same time, so they share no list.
func TestFormBesideAClickSharesNoList(t *testing.T) {
	w := newPhotoWorld(t, &photoController{change: "the list that is only on the page", mount: "always", click: "nothing"})
	w.besideAClick(t, false)
	w.wantShown(t, "saw=mine")
}

type sumState struct {
	Sum int `lvt:"persist,sync"`
}

type sumController struct{ clicks, release chan struct{} }

func (c *sumController) Mount(s sumState, _ *Context) (sumState, error) { return s, nil }

func (c *sumController) Slow(s sumState, _ *Context) (sumState, error) {
	c.clicks <- struct{}{}
	<-c.release
	return s, nil
}

func (c *sumController) Add(s sumState, _ *Context) (sumState, error) {
	s.Sum++
	return s, nil
}

// A different tab changes a stored number while the click runs. A form beside the click starts
// from the store, and not from its page.
func TestFormBesideAClickReadsTheStore(t *testing.T) {
	t.Chdir(t.TempDir())
	waitForLoop(t, 10*time.Millisecond)
	c := &sumController{clicks: make(chan struct{}, 1), release: make(chan struct{}, 1)}
	srv, _, _ := setupTopicServerH(t, c, AsState(&sumState{}), `<p>{{printf "sum-%d" .Sum}}</p>`,
		WithAuthenticator(headerGroupAuth{}), WithUpload("doc", UploadConfig{MaxFileSize: 100_000}))
	p := loadPageOf(t, srv, "/", "g1")
	ws, other := p.connect(t, "/"), loadPageOf(t, srv, "/", "g1").connect(t, "/")
	ws.send(t, "slow", nil)
	receive(t, "the click", c.clicks)
	other.send(t, "add", nil)
	other.until(t, "sum-1")
	wantStatus(t, "the form", p.saveFile("add", 7), http.StatusNoContent)
	c.release <- struct{}{}
	ws.until(t, "sum-2")
}

// If both change the same list, Mount decides. If it fails, it runs again.
func TestPhotoWhenMountFails(t *testing.T) {
	w := newPhotoWorld(t, &photoController{change: "the same list", mount: "always", click: "a new list"})
	w.ws.send(t, "slow", nil)
	receive(t, "the click", w.c.clicks)
	go func() { w.done <- w.p.saveFile("save", 7) }()
	receive(t, "the form", w.c.forms)
	w.c.mu.Lock()
	w.c.failures = 2
	w.c.mu.Unlock()
	w.c.formEnd <- struct{}{}
	receive(t, "the answer", w.done)
	w.c.clickEnd <- struct{}{}
	w.all += w.ws.until(t, "PHOTO } {bob  DONE")
	w.wantShown(t, "rows=PHOTO", "rows=DONE")
}

// A form ends beside a click, and Mount then redirects. The reply to the click takes the user away.
func TestPhotoWhenMountRedirects(t *testing.T) {
	w := newPhotoWorld(t, &photoController{change: "the same list", mount: "always", click: "a new list", away: "yes"})
	w.ws.send(t, "slow", nil)
	receive(t, "the click", w.c.clicks)
	go func() { w.done <- w.p.saveFile("save", 7) }()
	receive(t, "the form", w.c.forms)
	w.c.formEnd <- struct{}{}
	receive(t, "the answer", w.done)
	w.c.mu.Lock()
	w.c.failures = 1
	w.c.mu.Unlock()
	w.c.clickEnd <- struct{}{}
	w.ws.until(t, `"location":"/away"`)
}

// The page connects while the form runs, and Mount loads a row that changed. So Mount runs again
// after the form. If it fails, the page stays, also if it redirects.
func TestPhotoRedirectOfAFailedMount(t *testing.T) {
	w := newPhotoWorld(t, &photoController{change: "a new list", mount: "always", away: "with the error"})
	go func() { w.done <- w.p.saveFile("save", 7) }()
	receive(t, "the form", w.c.forms)
	_ = w.ws.ws.Close()
	w.c.store("bob", func(row *photoRow) { row.Done = "DONE" })
	w.ws = w.p.connect(t, "/")
	w.c.mu.Lock()
	w.c.failures = 1
	w.c.mu.Unlock()
	w.c.formEnd <- struct{}{}
	receive(t, "the answer", w.done)
	for start := time.Now(); ; time.Sleep(time.Millisecond) {
		w.c.mu.Lock()
		left := w.c.failures
		w.c.mu.Unlock()
		if left == 0 {
			break
		}
		if time.Since(start) > 5*time.Second {
			t.Fatal("Mount did not run again")
		}
	}
	w.ws.send(t, "touch", nil)
	if all := w.ws.until(t, `"action":"touch"`); strings.Contains(all, "/away") {
		t.Errorf("the page goes away: %s", all)
	}
}

// The WebSocket breaks while the form runs, and Mount of the new one reads the old row.
func TestPhotoOnANewSocket(t *testing.T) {
	for _, before := range []bool{true, false} {
		t.Run(fmt.Sprintf("the page connects before the end of the method %v", before), func(t *testing.T) {
			w := newPhotoWorld(t, &photoController{change: "the same list", mount: "always", commits: 200 * time.Millisecond})
			go func() { w.done <- w.p.saveFile("save", 7) }()
			receive(t, "the form", w.c.forms)
			_ = w.ws.ws.Close()
			if !before {
				w.c.formEnd <- struct{}{}
			}
			w.ws = w.p.connect(t, "/")
			if before {
				w.c.formEnd <- struct{}{}
			}
			w.all = asText(w.ws.first)
			receive(t, "the answer", w.done)
			w.all += w.ws.until(t, "PHOTO")
			w.wantShown(t, "rows=PHOTO")
		})
	}
}

// The template does not read a map that other goroutines write, so core must not read it too.
func TestSharedMapBesideAClick(t *testing.T) {
	c := &photoController{change: "the same list", mount: "always", click: "the same list", hub: map[string]int{}}
	stop := make(chan struct{})
	var writes sync.WaitGroup
	defer writes.Wait()
	defer close(stop)
	writes.Go(func() {
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
				c.hub[fmt.Sprint(i%2000)] = i // only this goroutine uses it
			}
		}
	})
	w := newPhotoWorld(t, c)
	w.besideAClick(t, false)
	w.wantShown(t, "rows=PHOTO", "rows=DONE")
}
