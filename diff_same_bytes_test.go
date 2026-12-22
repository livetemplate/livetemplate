package livetemplate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"sync/atomic"
	"testing"

	"github.com/livetemplate/livetemplate/internal/olddiff"
)

// With DIFF_CHECK set, each comparison of this package's tests also runs the
// old code, and the two must give the same bytes.
var diffsChecked atomic.Int64

func init() {
	if os.Getenv("DIFF_CHECK") != "" {
		diffCheck = checkDiff
	}
}

func checkDiff(oldTree, newTree, changes *treeNode) {
	got, err := json.Marshal(changes)
	if err != nil {
		panic(err)
	}
	want, err := json.Marshal(olddiff.CompareTreesAndGetChangesWithPath(oldTree, newTree, false, "", olddiff.FindRangeConstructMatches(oldTree, newTree)))
	if err != nil {
		panic(err)
	}
	if !bytes.Equal(got, want) {
		from, _ := json.Marshal(oldTree)
		to, _ := json.Marshal(newTree)
		panic(fmt.Sprintf("the new comparison sends\n  %s\nthe old one sends\n  %s\nfrom\n  %s\nto\n  %s", got, want, from, to))
	}
	if n := diffsChecked.Add(1); n%50000 == 0 {
		fmt.Fprintf(os.Stderr, "the old and the new comparison gave the same bytes %d times\n", n)
	}
}

// TestDiffSameBytes makes random updates of the shapes that the generator of
// TestFuzzUpdateParity does not have.
func TestDiffSameBytes(t *testing.T) {
	before := diffCheck
	diffCheck = checkDiff
	defer func() { diffCheck = before }()
	for seed := range 900 {
		r := rand.New(rand.NewSource(int64(seed)))
		src := zT[seed%len(zT)]
		tmpl := Must(New("shapes"))
		if _, err := tmpl.Parse(src); err != nil {
			t.Fatal(err)
		}
		s := zState{Title: "t", A: zrows(r, 2, 12), B: zrows(r, 1, 12), M: map[string]string{"a": "1", "b": "2"}}
		for range 12 {
			if err := tmpl.ExecuteUpdates(&bytes.Buffer{}, s); err != nil {
				t.Fatal(err)
			}
			if !tmpl.hasInitialTree {
				t.Fatalf("Build does not work for %s", src)
			}
			s.A, s.B = zmut(r, s.A, 2), zmut(r, s.B, 1)
			if r.Intn(4) == 0 {
				s.On = !s.On
			}
			if r.Intn(4) == 0 {
				s.Title += "x"
			}
			if r.Intn(4) == 0 {
				if s.P == nil {
					x := zr(r, 1)
					s.P = &x
				} else {
					s.P = nil
				}
			}
			m := map[string]string{}
			for k, v := range s.M {
				m[k] = v
			}
			m[string(rune('a'+r.Intn(6)))] = s.Title
			if r.Intn(3) == 0 {
				delete(m, "b")
			}
			s.M = m
		}
	}
	t.Logf("%d comparisons", diffsChecked.Load())
}

type zRow struct {
	ID, Text, Note, Kind string
	Mark, Show           bool
	Kids                 []zRow
	Tags                 []string
}
type zState struct {
	Title string
	On    bool
	A, B  []zRow
	M     map[string]string
	P     *zRow
}

var zT = []string{
	`<div>{{.Title}}<ul>{{range .A}}<li data-key="{{.ID}}">{{.Text}}{{if .Mark}}<b>{{.Note}}</b>{{else}}<i>{{.Text}}</i>{{end}}</li>{{else}}<p>{{.Title}}</p>{{end}}</ul></div>`,
	`{{range .A}}<li data-key="{{.ID}}">{{if .Mark}}<b>x</b>{{else}}<i>x</i>{{end}}</li>{{end}}`,
	`<div>{{range .A}}<li data-key="{{.ID}}">{{.Text}}<ul>{{range .Kids}}<li data-key="{{.ID}}">{{.Text}}{{if .Mark}}<b>{{.Note}}</b>{{end}}{{range .Tags}}<i>{{.}}</i>{{end}}</li>{{else}}no{{end}}</ul></li>{{end}}</div>`,
	`<div>{{if .On}}{{range .A}}<li data-key="{{.ID}}">{{.Text}}</li>{{end}}{{else}}{{range .B}}<li data-key="{{.ID}}"><b>{{.Text}}</b></li>{{end}}{{end}}</div>`,
	`<div>{{range .A}}<li data-key="{{.ID}}">{{.Text}}</li>{{else}}{{range .B}}<li data-key="{{.ID}}">{{.Text}}</li>{{end}}{{end}}{{range .B}}<li data-key="{{.ID}}">{{.Text}}</li>{{end}}</div>`,
	`{{define "n"}}<li data-key="{{.ID}}">{{.Text}}{{if .Kids}}<ul>{{range .Kids}}{{template "n" .}}{{end}}</ul>{{end}}</li>{{end}}<ul>{{range .A}}{{template "n" .}}{{end}}</ul>`,
	`<div>{{range $k, $v := .M}}<p id="{{$k}}">{{$v}}</p>{{end}}{{with .P}}<u>{{.Text}}{{range .Kids}}<li>{{.Text}}</li>{{end}}</u>{{else}}<s>none</s>{{end}}</div>`,
	`<div>{{range .A}}{{range .Kids}}<i>{{.Text}}</i>{{end}}{{end}}|{{range .B}}x{{end}}|{{range .B}}{{if .Show}}<li data-key="{{.ID}}">{{.Text}}</li>{{end}}{{end}}</div>`,
	`<div>{{range .A}}<li data-key="r-{{.ID}}-{{.Kind}}">{{.Text}}{{with .Note}}<b>{{.}}</b>{{end}}</li>{{end}}{{range .B}}<p>{{.Text}}</p>{{end}}</div>`,
}

func zr(r *rand.Rand, d int) zRow {
	t := []string{"a", "b", "", "c&"}
	x := zRow{ID: fmt.Sprint(r.Intn(40)), Text: t[r.Intn(4)], Note: t[r.Intn(4)], Kind: t[r.Intn(2)], Mark: r.Intn(3) == 0, Show: r.Intn(4) > 0}
	for i := r.Intn(3); i > 0; i-- {
		x.Tags = append(x.Tags, t[r.Intn(4)])
	}
	if d > 0 {
		x.Kids = zrows(r, d-1, 5)
	}
	return x
}
func zrows(r *rand.Rand, d, n int) []zRow {
	out := []zRow{}
	seen := map[string]bool{}
	for i := r.Intn(n); i > 0; i-- {
		x := zr(r, d)
		if seen[x.ID] && r.Intn(30) > 0 {
			continue
		}
		seen[x.ID] = true
		out = append(out, x)
	}
	return out
}
func zmut(r *rand.Rand, in []zRow, d int) []zRow {
	out := append([]zRow{}, in...)
	for n := r.Intn(4); n > 0; n-- {
		switch c := r.Intn(8); {
		case c == 0:
			r.Shuffle(len(out), func(i, j int) { out[i], out[j] = out[j], out[i] })
		case c == 1 && len(out) > 0:
			i := r.Intn(len(out))
			out = append(out[:i:i], out[i+1:]...)
		case c == 2:
			for k := r.Intn(7); k >= 0; k-- {
				x := zr(r, d)
				x.ID = fmt.Sprint(100 + r.Intn(900))
				i := r.Intn(len(out) + 1)
				out = append(out[:i:i], append([]zRow{x}, out[i:]...)...)
			}
		case c == 3 && len(out) > 0:
			i := r.Intn(len(out))
			id := out[i].ID
			out[i] = zr(r, d)
			out[i].ID = id
		case c == 4 && len(out) > 0:
			i := r.Intn(len(out))
			out[i].Mark = !out[i].Mark
		case c == 5 && len(out) > 0:
			i := r.Intn(len(out))
			out[i].Kids = zmut(r, out[i].Kids, 0)
		case c == 6 && r.Intn(4) == 0:
			out = []zRow{}
		case c == 7 && len(out) > 0:
			i := r.Intn(len(out))
			out[i].Text += "z"
		}
	}
	return out
}
