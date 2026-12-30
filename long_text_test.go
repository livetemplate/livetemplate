package livetemplate

import (
	"fmt"
	"io"
	"math/rand/v2"
	"runtime"
	"strings"
	"testing"

	"github.com/livetemplate/livetemplate/inspect"
	"github.com/livetemplate/livetemplate/internal/build"
	"github.com/livetemplate/livetemplate/internal/fuzz/invariants"
	"github.com/livetemplate/livetemplate/internal/send"
)

type longNote struct {
	Key, Text string
	Tags      []string
}

type longState struct {
	Title, Intro, Note, Style string
	Open, Wide                bool
	Notes, Plain              []longNote
}

// The page has a long text in each kind of place: a slot, an attribute with a block, an
// {{if}} with two sides that share a text, a {{with}}, a list that core keeps small, and a
// list with lists, which keeps its rows.
const longPage = `<main title="{{if .Wide}}wide {{end}}{{.Style}}"><h1>{{.Title}}</h1><p>{{.Intro}}</p>
{{if .Open}}<section><b>{{.Title}}</b>{{if .Wide}}<p>{{.Intro}}</p>{{else}}<i>{{.Intro}}</i>{{end}}<p>{{.Note}}</p></section>{{else}}<p>{{.Note}}</p>{{end}}
{{with .Note}}<aside>{{.}}{{if $.Wide}} {{$.Title}}{{end}}</aside>{{end}}
<ul>{{range .Plain}}<li data-key="{{.Key}}">{{.Text}}</li>{{end}}</ul>
{{range .Notes}}<div data-key="{{.Key}}"><p>{{.Text}}</p>{{if $.Open}}<p>{{$.Intro}}</p>{{end}}{{range .Tags}}<i>{{.}}</i>{{end}}</div>{{else}}<p>{{.Intro}}</p>{{end}}</main>`

// longTextOf gives one of a few texts. Most are long, and many have the same length.
func longTextOf(r *rand.Rand) string {
	return strings.Repeat(string(rune('a'+r.IntN(3))), []int{0, 5, build.LongText, build.LongText + 1, 400, 400}[r.IntN(6)]) + []string{"", " <&\" "}[r.IntN(2)]
}

func (s longState) next(r *rand.Rand) longState {
	for range 1 + r.IntN(2) {
		switch r.IntN(9) {
		case 0:
			s.Title = longTextOf(r)
		case 1:
			s.Intro = longTextOf(r)
		case 2:
			s.Note = longTextOf(r)
		case 3:
			s.Style = longTextOf(r)
		case 4:
			s.Open = !s.Open
		case 5:
			s.Wide = !s.Wide
		case 6:
			s.Notes = nextNotes(r, s.Notes)
		case 7:
			s.Plain = nextNotes(r, s.Plain)
		}
	}
	return s
}

func nextNotes(r *rand.Rand, old []longNote) []longNote {
	notes := append([]longNote(nil), old...)
	switch n := len(notes); {
	case n == 0 || n < 5 && r.IntN(3) == 0:
		note := longNote{Key: fmt.Sprint("n", r.IntN(1000)), Text: longTextOf(r), Tags: []string{longTextOf(r)}}
		at := r.IntN(n + 1)
		return append(notes[:at:at], append([]longNote{note}, notes[at:]...)...)
	case r.IntN(4) == 0:
		at := r.IntN(n)
		return append(notes[:at], notes[at+1:]...)
	case r.IntN(4) == 0:
		r.Shuffle(n, func(a, b int) { notes[a], notes[b] = notes[b], notes[a] })
	case r.IntN(2) == 0:
		notes[r.IntN(n)].Text = longTextOf(r)
	default:
		notes[r.IntN(n)].Tags = []string{longTextOf(r), longTextOf(r)}
	}
	return notes
}

func longTextsIn(v any) (n int) {
	switch v := v.(type) {
	case string:
		if len(v) > build.LongText {
			return 1
		}
	case *treeNode:
		for _, value := range v.Dynamics {
			n += longTextsIn(value)
		}
		if v.Range != nil {
			for _, row := range v.Range.Items {
				n += longTextsIn(row)
			}
		}
	}
	return n
}

// TestLongTexts: the server copy has no long text, and the browser still has the right page
// after each update.
func TestLongTexts(t *testing.T) {
	t.Parallel()
	plain := Must(New("long", WithParseText(longPage)))
	records := inspect.NewRecorder(inspect.Info{}, nil)
	recorded := Must(New("long", WithParseText(longPage), WithInspect(records)))
	for run := range uint64(80) {
		tmpl := plain
		if run%4 == 0 { // a record needs the texts, and says itself if an update is wrong
			tmpl = recorded
		}
		r := rand.New(rand.NewPCG(run, 2))
		page, state := tmpl.NewPage(), longState{}
		var shown any
		for update := range 60 {
			if update > 0 {
				state = state.next(r)
			}
			var message strings.Builder
			if err := page.Update(&message, state); err != nil {
				t.Fatal(err)
			}
			tree, _, err := send.Decode([]byte(message.String()))
			if err != nil {
				t.Fatal(err)
			}
			if shown, err = send.Apply(shown, tree); err != nil {
				t.Fatalf("run %d, update %d: %v\n%s", run, update, err, message.String())
			}
			full, err := tmpl.program.Update(tmpl.data(state, nil, nil, false), nil, false)
			if err != nil {
				t.Fatal(err)
			}
			want, err := htmlOf(invariants.TreeToMap(full.Tree))
			if err != nil {
				t.Fatal(err)
			}
			got, err := treeHTML([]byte(`{"tree":` + jsonOf(t, shown) + `}`))
			if err != nil {
				t.Fatal(err)
			}
			if got != want {
				t.Fatalf("run %d, update %d: the browser shows\n%s\nwant\n%s\nmessage: %s", run, update, got, want, message.String())
			}
			if n := longTextsIn(page.copy); n > 0 {
				t.Fatalf("run %d, update %d: the server copy has %d long texts", run, update, n)
			}
			if all := records.Records(); tmpl == recorded && !all[len(all)-1].Fault.None {
				t.Fatalf("run %d, update %d: the record says %+v", run, update, all[len(all)-1].Fault)
			}
		}
	}
}

// TestLongTextNeedsNoMemory: ten pages with a text of 1 MB do not have ten copies of it.
func TestLongTextNeedsNoMemory(t *testing.T) {
	tmpl := Must(New("long", WithParseText(`<p>{{.Title}}</p>{{if .Open}}<p>{{.Intro}}</p>{{end}}`)))
	state := longState{Intro: strings.Repeat("a long text & more. ", 50_000), Open: true}
	before := heapNow()
	pages := make([]*Page, 10)
	for i := range pages {
		pages[i] = tmpl.NewPage()
		for _, state.Title = range []string{"a", "b"} {
			if err := pages[i].Update(io.Discard, state); err != nil {
				t.Fatal(err)
			}
		}
	}
	if grew := heapNow() - before; grew > 1_000_000 {
		t.Errorf("the pages need %d bytes", grew)
	}
	runtime.KeepAlive(pages)
	runtime.KeepAlive(state)
}
