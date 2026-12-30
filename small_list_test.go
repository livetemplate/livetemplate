package livetemplate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"runtime"
	"testing"

	"github.com/livetemplate/livetemplate/inspect"
	"github.com/livetemplate/livetemplate/internal/parse"
)

type wideRow struct{ ID, A, B, C string }

type wideState struct{ Rows []wideRow }

// wideRows makes a list of rows with four texts. The text of row changed is new.
func wideRows(n, changed int, text string) wideState {
	rows := make([]wideRow, n)
	for i := range rows {
		rows[i] = wideRow{fmt.Sprintf("row-%d", i), fmt.Sprintf("name %d", i), "a longer text of the row", "open"}
	}
	rows[changed].C = text
	return wideState{rows}
}

const widePage = `<table>{{range .Rows}}<tr data-key="{{.ID}}"><td>{{.A}}</td><td>{{.B}}</td><td>{{.C}}</td></tr>{{end}}</table>`

func newPage(t testing.TB, src string) *Page {
	t.Helper()
	tmpl, err := New("page", WithParseText(src))
	if err != nil {
		t.Fatal(err)
	}
	return tmpl.NewPage()
}

// TestDiffAllocs: Diff and Retain make no text for a row, and no copy of it.
func TestDiffAllocs(t *testing.T) {
	if raceEnabled {
		t.Skip("-race changes the number of allocations")
	}
	page := newPage(t, widePage)
	var built []parse.Output // Retain takes the rows out of a tree, so each round has its own
	for i := range 22 {
		b, err := page.build(page.template.data(wideRows(1000, 500, fmt.Sprint(i)), nil, nil, false), nil)
		if err != nil {
			t.Fatal(err)
		}
		built = append(built, b)
	}
	update := func() {
		page.retain(built[0], page.diff(built[0], nil), nil)
		built = built[1:]
	}
	update()
	if n := testing.AllocsPerRun(20, update); n > 40 {
		t.Errorf("one changed value in 1,000 rows has %v allocations in Diff and Retain, want at most 40", n)
	}
}

// TestOpenPageMemory measures what the server keeps for an open page.
func TestOpenPageMemory(t *testing.T) {
	if raceEnabled {
		t.Skip("-race changes the memory")
	}
	grid := newWideTableController(50, 20)
	seats := func(taken string) (state wideTableState) {
		clear(grid.taken)
		grid.taken[taken] = true
		grid.project(&state)
		return state
	}
	heap := func() int64 {
		runtime.GC()
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return int64(m.HeapAlloc)
	}
	for _, c := range []struct {
		name, src string
		states    []any
		limit     int64
	}{
		{"1,000 rows of four texts", widePage, []any{wideRows(1000, 1, "a"), wideRows(1000, 2, "b")}, 70 << 10},
		{"a table without data-key", wideTableTemplate, []any{seats("R12-7"), seats("R31-4")}, 20 << 10},
	} {
		first := newPage(t, c.src)
		kept := int64(math.MaxInt64)
		// Memory of earlier tests can become free during a measurement, so the smallest counts.
		for try := 0; try < 3 && kept > c.limit; try++ {
			pages := make([]*Page, 17)
			for i := range pages {
				pages[i] = first.template.NewPage()
				for _, state := range c.states {
					if err := pages[i].Update(io.Discard, state); err != nil {
						t.Fatal(err)
					}
				}
			}
			all := heap()
			clear(pages[1:]) // the first page keeps what all pages share
			kept = min(kept, (all-heap())/int64(len(pages)-1))
			runtime.KeepAlive(pages)
		}
		if t.Logf("%s: %d bytes", c.name, kept); kept > c.limit {
			t.Errorf("%s: an open page keeps %d bytes, want at most %d", c.name, kept, c.limit)
		}
	}
}

// TestNoHashLeaves: the hashes of a small list have another seed in each
// process. So a hash in a message or in a record makes two processes differ.
func TestNoHashLeaves(t *testing.T) {
	if os.Getenv("NO_HASH_LEAVES") == "" {
		var out [2][]byte
		for i := range out {
			cmd := exec.Command(os.Args[0], "-test.run=^TestNoHashLeaves$")
			cmd.Env = append(os.Environ(), "NO_HASH_LEAVES=1")
			var err error
			if out[i], err = cmd.Output(); err != nil {
				t.Fatalf("%v\n%s", err, out[i])
			}
			out[i], _, _ = bytes.Cut(out[i], []byte("\nPASS"))
		}
		if !bytes.Contains(out[0], []byte(`["u",`)) || !bytes.Equal(out[0], out[1]) {
			t.Errorf("two processes write\n%s\nand\n%s", out[0], out[1])
		}
		return
	}
	rec := inspect.NewRecorder(inspect.Info{}, nil)
	tmpl, err := New("page", WithInspect(rec), WithParseText(widePage+`<ul>{{range .Rows}}<li>{{.A}}{{if eq .C "done"}}<b>{{.B}}</b>{{end}}</li>{{end}}</ul>`))
	if err != nil {
		t.Fatal(err)
	}
	page := tmpl.NewPage()
	a := wideRows(5, 1, "done")
	for _, state := range []wideState{a, wideRows(5, 2, "done"), {a.Rows[1:]}, {[]wideRow{a.Rows[3], a.Rows[0]}}, a, {}} {
		if err := page.Update(os.Stdout, state); err != nil {
			t.Fatal(err)
		}
	}
	if err := json.NewEncoder(os.Stdout).Encode(rec.Records()); err != nil {
		t.Fatal(err)
	}
}
