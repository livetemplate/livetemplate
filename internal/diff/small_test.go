package diff

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"

	"github.com/livetemplate/livetemplate/internal/build"
	"github.com/livetemplate/livetemplate/internal/context"
	"github.com/livetemplate/livetemplate/internal/parse"
)

// TestSmallIsAsFull goes through random states. The changes against the small
// copy are those against the full rows, and what Diff leaves for Retain is what
// Retain makes itself.
func TestSmallIsAsFull(t *testing.T) {
	const inPart = `<ul>{{range .List}}<li data-key="{{.ID}}">{{if .Done}}<p>{{.Text}}<u title="{{.Text}}">{{if .Tags}}<b>{{.Text}}</b>{{else}}{{.ID}}{{end}}</u></p>{{else}}{{.Text}}{{end}}|{{.Done}}</li>{{end}}</ul>`
	const noKey = `<ul>{{range .List}}<li>{{.ID}}{{if .Done}}<b>{{.Text}}</b>{{end}}</li>{{end}}</ul>`
	const mixedKey = `<ul>{{range .List}}<li data-key="{{.ID}}">{{if .Done}}{{.Text}}{{end}}{{if .Tags}}<b>{{.Text}}</b>{{else}}<i>{{.Done}}</i>{{end}}</li>{{end}}</ul>`
	const noKeyIn = `<ul>{{range .List}}<li>{{.ID}}{{range .Tags}}<b>{{.Text}}</b>{{end}}</li>{{end}}</ul>`
	const twoKinds = `<ul>{{range .List}}{{if .ID}}<li data-key="{{.ID}}">{{.Text}}</li>{{end}}{{end}}</ul>` // hashes when two IDs repeat
	r := rand.New(rand.NewPCG(1, 2))
	updates, nexts, sameFull, switched := 0, 0, 0, 0
	for name, src := range map[string]string{"rows": rows, "parts": parts, "twoKey": twoKey, "ifKey": ifKey, "swap": swap, "inPart": inPart, "mixedKey": mixedKey, "noKey": noKey, "noKeyIn": noKeyIn, "twoKinds": twoKinds} {
		program, err := parse.Compile("page", nil, []parse.Source{{Name: "page", Text: src}}, parse.Options{})
		if err != nil {
			t.Fatal(err)
		}
		tree := func(p page) *TreeNode {
			out, err := program.Update(context.NewData(p, nil), nil, false)
			if err != nil {
				t.Fatal(err)
			}
			return out.Tree
		}
		for run := range 200 {
			state := page{On: true}
			copyOf := func(l []todo) []todo { return append([]todo(nil), l...) }
			for i := range r.IntN(7) {
				state.List = append(state.List, todo{ID: fmt.Sprint(i), Text: "t"})
			}
			kept, full := tree(state), tree(state)
			TransitionToStreamMode(kept)
			for step := range 20 {
				state.List = copyOf(state.List)
				for range r.IntN(3) {
					n := len(state.List)
					switch k := r.IntN(8); {
					case n == 0 || k == 0:
						at := r.IntN(n + 1)
						id := fmt.Sprint(100*run + 10*step + r.IntN(9))
						if n > 0 && r.IntN(5) == 0 {
							id = state.List[r.IntN(n)].ID
						}
						state.List = append(state.List[:at:at], append([]todo{{ID: id, Text: "new"}}, state.List[at:]...)...)
					case k == 1:
						at := r.IntN(n)
						state.List = append(state.List[:at:at], state.List[at+1:]...)
					case k == 2:
						i, j := r.IntN(n), r.IntN(n)
						state.List[i], state.List[j] = state.List[j], state.List[i]
					case k == 3:
						on := r.IntN(2) == 0
						for i := range state.List {
							state.List[i].Done = on
						}
					case k == 4:
						state.List[r.IntN(n)].Done = r.IntN(2) == 0
					case k == 5:
						state.List[r.IntN(n)].Tags = make([]todo, r.IntN(3))
					case k == 6 && r.IntN(10) == 0:
						state.On = !state.On
					default:
						state.List[r.IntN(n)].Text = []string{"", "a", "b", "<c>"}[r.IntN(4)]
					}
				}
				next := tree(state)
				got, _ := json.Marshal(Compare(kept, next, nil))
				want, _ := json.Marshal(Compare(full, tree(state), nil))
				if name == "twoKinds" && len(state.List) > 0 && kept.Dynamics[0].(*TreeNode).Range != nil &&
					kept.Dynamics[0].(*TreeNode).Range.HashKeys != next.Dynamics[0].(*TreeNode).Range.HashKeys {
					switched++
				}
				if string(want) == "{}" && strings.HasPrefix(string(got), `{"0":{"d":`) && repeatedKey(next.Dynamics[0].(*TreeNode).Range) {
					sameFull++ // as before: a small list with a repeated key always goes in full
				} else if string(got) != string(want) {
					t.Fatalf("%s:\n  %s\nwant\n  %s", name, got, want)
				}
				if string(got) != "{}" {
					updates++
				}
				if list, ok := next.Dynamics[0].(*build.TreeNode); ok && list.Range != nil && list.Range.Next != nil {
					nexts++
					rd := *list.Range
					if own := small(&rd); !reflect.DeepEqual(own, rd.Next) {
						t.Fatalf("%s: Diff leaves\n  %+v\nand Retain makes\n  %+v", name, rd.Next, own)
					}
				}
				TransitionToStreamMode(next)
				kept, full = next, tree(state)
			}
		}
	}
	if updates == 0 || nexts == 0 || sameFull == 0 || switched == 0 {
		t.Error("a kind of update did not happen")
	}
	t.Logf("%d updates, and Retain takes %d lists from Diff. %d lists with a repeated key went again without a change. %d changes of the kind of key", updates, nexts, sameFull, switched)
}

func repeatedKey(list *RangeData) bool {
	return len(placeOf(list.Keys)) < len(list.Keys)
}

// smallList is the server copy of the list of a page.
func smallList(t *testing.T, src string, l ...todo) (tree *TreeNode, list *RangeData) {
	t.Helper()
	tree = buildTree(t, src, page{List: l})
	TransitionToStreamMode(tree)
	list = tree.Dynamics[0].(*TreeNode).Range
	if !list.IsStreamMode() {
		t.Fatal("the list kept its rows")
	}
	return tree, list
}

const hashKeys = `<ul>{{range .List}}<li>{{.Text}}{{if .Done}}<b>{{.ID}}</b>{{end}}</li>{{end}}</ul>`

// TestSameKeyOtherRow: a key that is a hash can, by chance or by intent, be the
// key of two rows. The rows differ in their second hash, so the list goes in full.
func TestSameKeyOtherRow(t *testing.T) {
	const page1 = `<ul>{{range .List}}<li>{{.ID}}{{if .Done}}<b>{{.Text}}</b>{{end}}{{range .Tags}}<i>{{.Text}}</i>{{end}}</li>{{end}}</ul>`
	first := todo{ID: "a"}
	for name, rows := range map[string][2]todo{
		"a text":                 {{ID: "b"}, {ID: "c"}},
		"a text in an if":        {{ID: "b", Text: "x", Done: true}, {ID: "b", Text: "y", Done: true}},
		"a row of an inner list": {{ID: "b", Tags: []todo{{Text: "x"}}}, {ID: "b", Tags: []todo{{Text: "y"}}}},
	} {
		old, list := smallList(t, page1, first, rows[0])
		if list.StreamState.Exemplar != nil || len(list.StreamState.Hashes) != 2 {
			t.Fatalf("%s: want one hash of each row, got %+v", name, list.StreamState)
		}
		next := buildTree(t, page1, page{List: []todo{first, rows[1]}})
		nextList := next.Dynamics[0].(*TreeNode).Range
		nextList.Keys[1] = list.StreamState.Keys[1]
		nextList.Items[1].(*TreeNode).AutoKey = nextList.Keys[1]
		rec := &Recorder{}
		got, err := json.Marshal(Compare(old, next, rec))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(string(got), `{"0":{"d":[`) {
			t.Errorf("%s: want the full list, got %s", name, got)
		}
		if d := rec.Decisions[len(rec.Decisions)-1]; d.Rule != FullKeys || d.Because != "A new row has the key of another old row." {
			t.Errorf("%s: the reason is %+v", name, d)
		}
	}
	row := func(texts ...interface{}) *TreeNode { return &TreeNode{Dynamics: texts} }
	if rowHash(row("a\x00b", "c")) == rowHash(row("a", "b\x00c")) {
		t.Error("the hash of a row does not see where a text ends")
	}
}

// TestHashesOfDiffAreKept: Retain takes the hashes from Diff. A list without a
// change keeps its old arrays, and a list with another kind of key gets new ones.
func TestHashesOfDiffAreKept(t *testing.T) {
	a, b, c := todo{ID: "1", Text: "a"}, todo{ID: "2", Text: "b"}, todo{ID: "3", Text: "c"}
	update := func(old *TreeNode, src string, l ...todo) *RangeData {
		t.Helper()
		next := buildTree(t, src, page{List: l})
		Compare(old, next, nil)
		list := *next.Dynamics[0].(*TreeNode).Range
		TransitionToStreamMode(next)
		if kept := next.Dynamics[0].(*TreeNode).Range; list.Next != nil && kept.StreamState != list.Next || kept.Items != nil || kept.Next != nil {
			t.Errorf("Diff leaves %p, and Retain keeps %+v", list.Next, kept)
		}
		return &list
	}
	for _, src := range []string{rows, hashKeys} {
		old, list := smallList(t, src, a, b)
		if next := update(old, src, a, b); next.StreamState != list.StreamState {
			t.Errorf("a list without a change does not keep its arrays: %s", src)
		}
		for _, l := range [][]todo{{a}, {b}, {b, a}, {a, b, c}, {a, c}, {c, a}} {
			if next := update(old, src, l...); next.Next == nil || next.Next == list.StreamState || len(next.Next.Keys) != len(l) {
				t.Errorf("%v: Diff leaves %+v for Retain", l, next.Next)
			}
		}
		if len(list.StreamState.Keys) != 2 || &update(old, src, a).Next.Hashes[0] == &list.StreamState.Hashes[0] {
			t.Error("a shorter list holds the memory of the old one")
		}
	}

	// The keys of rows with an empty data-key are hashes.
	const twoKinds = `<ul>{{range .List}}{{if .ID}}<li data-key="{{.ID}}">{{.Text}}</li>{{end}}{{end}}</ul>`
	old, list := smallList(t, twoKinds, a, b)
	next := update(old, twoKinds, a, todo{ID: "1", Text: "x"})
	if list.HashKeys == next.HashKeys {
		t.Fatal("the kind of key did not change")
	}
	if next.Next != nil {
		t.Errorf("Diff leaves hashes of the old kind: %+v", next.Next)
	}
}

// TestChangedValueIsSmall: one changed value in 1,000 rows is a small message.
func TestChangedValueIsSmall(t *testing.T) {
	old, next := createTreeNodeRangeTree(1000), createTreeNodeRangeTree(1000)
	oldPage := listPage(old)
	if TransitionToStreamMode(oldPage); !old.Range.IsStreamMode() {
		t.Fatal("the list kept its rows")
	}
	next.Range.Items = listChanges["Update"](next.Range.Items)
	got, err := json.Marshal(Compare(oldPage, listPage(next), nil))
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"0":[["u","item-500",{"2":"updated"}]]}`; string(got) != want || len(got) > 40 {
		t.Errorf("the message has %d bytes: %s, want %s", len(got), got, want)
	}
}
