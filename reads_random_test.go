package livetemplate

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type rndRow struct {
	ID, List, Tag string
	Read          bool
}

// rndDB is the store of the random test.
type rndDB struct {
	set    string
	mu     sync.Mutex
	rows   []rndRow
	random *rand.Rand
	quiet  atomic.Bool // no more errors
	works  atomic.Int32
	mounts atomic.Int32
}

func (d *rndDB) n(n int) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.random.IntN(n)
}

func (d *rndDB) pick(of ...string) string { return of[d.n(len(of))] }

func (d *rndDB) query(ctx context.Context, list, tag string) []rndRow {
	var where []string
	if list != "" {
		where = append(where, "list", list)
	}
	if tag != "" {
		where = append(where, "tag", tag)
	}
	Reads(ctx, d.set, where...)
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(d.rows), func(r rndRow) bool {
		return list != "" && r.List != list || tag != "" && r.Tag != tag
	})
}

// told calls Changed as a store does: with the rows as they were and are, with a part of
// their fields, or with none.
func (d *rndDB) told(ctx context.Context, rows ...rndRow) {
	if len(rows) == 0 {
		return
	}
	var fields []map[string]string
	how := d.n(8)
	for _, r := range rows {
		switch how {
		case 0:
			fields = append(fields, map[string]string{"list": r.List})
		case 1:
		case 2: // a row without a filtered field
			fields = append(fields, map[string]string{"id": r.ID})
		case 3: // more rows than a change names
			for range maxRows + 1 {
				fields = append(fields, map[string]string{"list": r.List, "tag": r.Tag})
			}
		default:
			fields = append(fields, map[string]string{"list": r.List, "tag": r.Tag})
		}
	}
	Changed(ctx, d.set, fields...)
}

func (d *rndDB) write(ctx context.Context) {
	d.mu.Lock()
	var changed []rndRow
	i := -1
	if len(d.rows) > 0 {
		i = d.random.IntN(len(d.rows))
	}
	switch kind := d.random.IntN(5); {
	case kind <= 1 || i < 0:
		r := rndRow{ID: "i" + strconv.Itoa(d.random.IntN(1_000_000)), List: []string{"a", "b"}[d.random.IntN(2)], Tag: []string{"x", "y"}[d.random.IntN(2)]}
		if !slices.ContainsFunc(d.rows, func(o rndRow) bool { return o.ID == r.ID }) {
			d.rows = append(d.rows, r)
			changed = []rndRow{r}
		}
	case kind == 2:
		changed = []rndRow{d.rows[i]}
		d.rows = slices.Delete(d.rows, i, i+1)
	case kind == 3:
		was := d.rows[i]
		d.rows[i].List = []string{"a", "b"}[d.random.IntN(2)]
		changed = []rndRow{was, d.rows[i]}
	default:
		was := d.rows[i]
		d.rows[i].Tag = []string{"x", "y"}[d.random.IntN(2)]
		changed = []rndRow{was, d.rows[i]}
	}
	d.mu.Unlock()
	d.told(ctx, changed...)
}

// markRead is a write of a Mount that ends: it marks what is not read yet.
func (d *rndDB) markRead(ctx context.Context, list string) {
	d.mu.Lock()
	var changed []rndRow
	for i := range d.rows {
		if d.rows[i].List == list && !d.rows[i].Read {
			d.rows[i].Read = true
			changed = append(changed, d.rows[i])
		}
	}
	d.mu.Unlock()
	d.told(ctx, changed...)
}

type rndState struct {
	List, Tag, Mode string
	Rows            []rndRow
	Note            string
}

const rndPage = `<h1>{{.List}}|{{.Tag}}|{{.Mode}}|</h1><ul>{{range .Rows}}<li data-key="{{.ID}}">{{.ID}} {{.List}} {{.Tag}} {{.Read}}</li>{{end}}</ul>`

type rndApp struct{ db *rndDB }

// Mount reads in one of three ways: itself, in the work of an Async, or itself and then it
// marks what it read. A refresh or its work can fail.
func (a *rndApp) Mount(s rndState, ctx *Context) (rndState, error) {
	d := a.db
	d.mounts.Add(1)
	if err := ctx.Subscribe("all"); err != nil {
		return s, err
	}
	if ctx.GetString("fail") != "" {
		return s, errors.New("the link failed")
	}
	// mark is 0 at a connect, so only a refresh, or a link with a change that waits, fails.
	refresh := ctx.shared.page.of.mark != 0
	fails := func() bool { return refresh && !d.quiet.Load() && d.n(4) == 0 }
	// Work can fail at each time. Before the query, only if the page waits for changes
	// already, because else nothing tells it of them.
	waits := ctx.shared.page.of.waits()
	time.Sleep(time.Duration(d.n(8)) * time.Millisecond)
	s.List, s.Tag, s.Mode = ctx.GetString("list"), ctx.GetString("tag"), ctx.GetString("mode")
	list, tag := s.List, s.Tag
	if s.Mode == "work" {
		Async(ctx, func(ctx context.Context) ([]rndRow, error) {
			d.works.Add(1)
			defer d.works.Add(-1)
			time.Sleep(time.Duration(d.n(20)) * time.Millisecond)
			if waits && !d.quiet.Load() && d.n(6) == 0 {
				return nil, errors.New("the work failed before its query")
			}
			rows := d.query(ctx, list, tag)
			time.Sleep(time.Duration(d.n(10)) * time.Millisecond)
			if !d.quiet.Load() && d.n(4) == 0 {
				return nil, errors.New("the work failed")
			}
			return rows, nil
		}, func(s rndState, rows []rndRow, err error) (rndState, error) {
			if err == nil {
				s.Rows = rows
			}
			return s, err
		})
	} else {
		s.Rows = d.query(ctx, list, tag)
		time.Sleep(time.Duration(d.n(5)) * time.Millisecond)
	}
	if s.Mode == "mark" && list != "" {
		d.markRead(ctx, list)
	}
	if fails() {
		return s, errors.New("the database is down")
	}
	return s, nil
}

func (a *rndApp) Write(s rndState, ctx *Context) (rndState, error) {
	a.db.write(ctx)
	return s, nil
}

func (a *rndApp) Fail(s rndState, ctx *Context) (rndState, error) {
	a.db.write(ctx)
	return s, errors.New("after the write")
}

func (a *rndApp) Note(s rndState, _ *Context) (rndState, error) {
	s.Note += "."
	return s, nil
}

// postOverHTTP sends an action over HTTP, to the address of a WebSocket.
func postOverHTTP(t *testing.T, address, action string) {
	t.Helper()
	r, err := http.NewRequest(http.MethodPost, "http"+strings.TrimPrefix(address, "ws"), strings.NewReader(`{"action":"`+action+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json")
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	// 500: the work of Mount, which is a part of Mount here, failed.
	if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusInternalServerError {
		t.Errorf("%s over HTTP: status %d", action, res.StatusCode)
	}
}

// Each open page equals a page that loads new, after random writes, also over HTTP, slow
// Mounts, errors, links that fail, closes, new sockets and hidden pages. LVT_READS_SEEDS says
// how many seeds run.
func TestReadsRandom(t *testing.T) {
	seeds, _ := strconv.Atoi(os.Getenv("LVT_READS_SEEDS"))
	if seeds == 0 {
		seeds = 4
	}
	old := hiddenPause
	t.Cleanup(func() { hiddenPause = old })
	hiddenPause = 150 * time.Millisecond
	for seed := range seeds {
		t.Run(strconv.Itoa(seed), func(t *testing.T) {
			t.Parallel()
			randomReads(t, uint64(seed))
		})
	}
}

func randomReads(t *testing.T, seed uint64) {
	d := &rndDB{set: "items " + t.Name() + strconv.Itoa(int(time.Now().UnixNano())), random: rand.New(rand.NewPCG(seed, 1))}
	address, h := serveTasks(t, &rndApp{d}, AsState(&rndState{}), rndPage)
	query := func() map[string]any {
		return map[string]any{"list": d.pick("a", "b", ""), "tag": d.pick("x", "y", "", ""), "mode": d.pick("", "", "work", "mark")}
	}
	url := func(q map[string]any) string {
		return fmt.Sprintf("%s?list=%s&tag=%s&mode=%s", address, q["list"], q["tag"], q["mode"])
	}
	var pages []*testPage
	for range 5 {
		pages = append(pages, openTestPage(t, url(query())))
	}
	for range 40 {
		i := d.n(len(pages))
		p := pages[i]
		switch d.n(16) {
		case 0, 1, 2:
			d.write(context.Background())
		case 3, 4:
			p.send("write", nil)
		case 5:
			p.send("fail", nil)
		case 6:
			p.send("note", nil)
		case 7:
			p.send(actionNavigate, query())
		case 8:
			q := query()
			q["fail"] = "1"
			p.send(actionNavigate, q)
		case 9:
			_ = p.ws.Close()
			pages[i] = openTestPage(t, url(query()))
		case 10:
			p.send(actionPing, map[string]any{"hidden": d.n(2) == 0})
		case 11:
			if err := h.Remount("all"); err != nil {
				t.Fatal(err)
			}
		case 12, 13: // an action without a WebSocket
			postOverHTTP(t, url(query()), d.pick("write", "write", "fail", "note"))
		default:
			time.Sleep(time.Duration(d.n(120)) * time.Millisecond)
		}
		time.Sleep(time.Duration(d.n(10)) * time.Millisecond)
	}
	d.quiet.Store(true)
	for _, p := range pages {
		p.send(actionPing, nil)
	}

	// Quiet: no Mount and no work for some time. After many errors in a row, a page can still
	// wait maxRetryPause for its next try.
	end := time.Now().Add(maxRetryPause + 15*time.Second)
	for i, p := range pages {
		for {
			before := d.mounts.Load()
			time.Sleep(150 * time.Millisecond)
			if d.mounts.Load() == before && d.works.Load() == 0 {
				shown := p.shown()
				_, q, _ := strings.Cut(shown, "<h1>")
				parts := strings.Split(q, "|")
				fresh := openTestPage(t, url(map[string]any{"list": parts[0], "tag": parts[1], "mode": parts[2]}))
				for range 2 { // the new page has no work left
					time.Sleep(100 * time.Millisecond)
					for d.works.Load() != 0 {
						time.Sleep(10 * time.Millisecond)
					}
				}
				want := fresh.shown()
				_ = fresh.ws.Close()
				if p.shown() == want {
					break
				}
				if time.Now().After(end) {
					t.Fatalf("seed %d, page %d is old:\n got %s\nwant %s", seed, i, p.shown(), want)
				}
			} else if time.Now().After(end) {
				t.Fatalf("seed %d: the pages do not get quiet: %d calls of Mount", seed, d.mounts.Load())
			}
		}
	}
}
