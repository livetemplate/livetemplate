package diff

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/livetemplate/livetemplate/inspect"
	"github.com/livetemplate/livetemplate/internal/fuzz/invariants"
)

// TestRules compares the rules with the list of rules that a reader sees.
func TestRules(t *testing.T) {
	var got, want []Rule
	for _, r := range Rules {
		got = append(got, *r)
	}
	for _, s := range inspect.Stages() {
		if s.ID != "diff" {
			continue
		}
		for _, l := range s.Lists {
			for _, r := range l.Rules {
				want = append(want, Rule{r.ID, r.When, r.Then})
			}
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("the rules of Diff are\n%v\nand inspect/stages.json has\n%v", got, want)
	}
}

func record(t *testing.T, src string, from, to page, hashes bool) *Recorder {
	t.Helper()
	oldTree, rec := buildTree(t, src, from), &Recorder{}
	if hashes {
		TransitionToStreamMode(oldTree)
	}
	newTree := buildTree(t, src, to)
	with := fmt.Sprint(invariants.TreeToMap(Compare(oldTree, newTree, rec)))
	if without := fmt.Sprint(invariants.TreeToMap(Compare(oldTree, newTree, nil))); with != without {
		t.Errorf("the recorder changes the update from\n  %s\nto\n  %s", without, with)
	}
	return rec
}

func TestDiffRecordsEachRule(t *testing.T) {
	a, b, c := todo{ID: "a", Text: "A"}, todo{ID: "b", Text: "B"}, todo{ID: "c", Text: "C"}
	list := func(l ...todo) page { return page{List: l} }
	edit := func(r todo, text string) todo { r.Text = text; return r }
	inside := func(l ...todo) page { return page{List: []todo{{ID: `x"]`, Tags: l}, {ID: "y"}}} }
	var old, scattered []todo
	for i := range 6 {
		r := todo{ID: fmt.Sprint(i)}
		old, scattered = append(old, r), append(scattered, r, todo{ID: fmt.Sprint(i) + "new"})
	}

	code := map[string]inspect.Location{}
	for _, s := range inspect.Stages() {
		for _, l := range s.Lists {
			for _, r := range l.Rules {
				code[r.ID] = r.Code
			}
		}
	}
	seen := map[string]bool{}
	for _, c := range []struct {
		name, src string
		from, to  page
		rows      bool // the server copy has the full rows
		want      []string
	}{
		{"texts", texts, page{Title: "x"}, page{Title: "y", On: true}, false, []string{
			"c8 yes at 0: The value changed.", "c7 yes at 1: ", "c3 yes at 2: "}},
		{"a part", texts, page{Title: "x", On: true}, page{Title: "y", On: true}, false, []string{
			"c8 yes at 0: The value changed.", "c6 yes at 1: ", "c8 yes at 1.0: The value changed.", "c3 yes at 2: "}},
		{"a part became a text", texts, page{On: true}, page{}, false, []string{
			"c3 yes at 0: ", "c8 yes at 1: A part of the page became a text.", "c3 yes at 2: "}},
		{"another branch", branch, page{On: true}, page{}, false, []string{"c5 yes at 0: "}},
		{"the else part", rows, list(a), list(), false, []string{"c5 yes at 0: The old value was a list, and the new value is not."}},
		{"a list again", rows, list(), list(a), false, []string{"c5 yes at 0: The new value is a list, and the old value was not."}},
		{"all rows of list l", rows, list(a, b, todo{ID: "d"}), list(b, edit(a, "x"), c), false, []string{
			"c4 yes at 0: ", `l1 yes at 0: Row "d" is not in the new list.`, `l2 yes at 0: A value in row "a" changed.`, "j1 yes at 0: ",
			`l3 yes at 0: Row "c" is not in the old list.`, `l4 yes at 0: Rows "b", "a" stay. Their new order is "b", "a".`, "x9 yes at 0: "}},
		{"one new row", rows, list(a, b), list(a, b, c), false, []string{
			"c4 yes at 0: ", "l1 no at 0: Each row of the old list is in the new list.", "l2 no at 0: No row that stays has a changed value.",
			`l3 yes at 0: Row "c" is not in the old list.`, "l4 no at 0: The rows that stay have the same order.", "x9 yes at 0: "}},
		{"two rows are gone", rows, list(a, b, c), list(c), false, []string{
			"c4 yes at 0: ", `l1 yes at 0: Rows "a", "b" are not in the new list.`, "l2 no at 0: No row that stays has a changed value.",
			"l3 no at 0: No row is new.", "l4 no at 0: The rows that stay have the same order.", "x9 yes at 0: "}},
		{"full rows", rows, list(a, b), list(a, edit(b, "x")), true, []string{
			"c4 yes at 0: ", "l1 no at 0: Each row of the old list is in the new list.",
			`c3 yes at 0["b"].0: `, `c8 yes at 0["b"].1: The value changed.`, `c3 yes at 0["b"].2: `,
			`l2 yes at 0: A value in row "b" changed.`, "j1 yes at 0: ", "l3 no at 0: No row is new.", "l4 no at 0: The rows that stay have the same order.", "x9 yes at 0: "}},
		{"another part in a row", rowParts, list(a, b), list(a, todo{ID: "b", Text: "B", Done: true}), false, []string{
			"c4 yes at 0: ", "l1 no at 0: Each row of the old list is in the new list.", `l2 yes at 0: A value in row "b" changed.`, "j1 yes at 0: ",
			"l3 no at 0: No row is new.", "l4 no at 0: The rows that stay have the same order.", "x9 yes at 0: "}},
		{"the template of the rows", swap, page{On: true, List: []todo{a}}, page{List: []todo{a}}, false, []string{"c4 yes at 0: ", "x2 yes at 0: The static HTML of the rows changed."}},
		{"the place of the key", ifKey, list(todo{ID: "a"}), list(todo{ID: "a", Done: true}), false, []string{"c4 yes at 0: ", "x2 yes at 0: The key is in another slot of the rows."}},
		{"two new rows with one key", rows, list(a), list(a, a), false, []string{"c4 yes at 0: ", `x5 yes at 0: Two rows of the new list have the key "a".`}},
		{"two old rows with one key", rows, list(b, a, a), list(a), false, []string{"c4 yes at 0: ", `x5 yes at 0: Two rows of the old list have the key "a".`}},
		{"new rows in many places", rows, list(old...), list(scattered...), false, []string{"c4 yes at 0: ", "x6 yes at 0: New rows are in 6 places."}},
		{"an inner list must go in full", nested, inside(old...), inside(scattered...), false, []string{
			"c4 yes at 0: ", "l1 no at 0: Each row of the old list is in the new list.",
			`c3 yes at 0["x&#34;]"].0: `, `c3 yes at 0["x&#34;]"].1: `, `c4 yes at 0["x&#34;]"].2: `, `x6 yes at 0["x&#34;]"].2: New rows are in 6 places.`,
			`l2 yes at 0: A value in row "x&#34;]" changed.`, "j1 yes at 0: ", "l3 no at 0: No row is new.", "l4 no at 0: The rows that stay have the same order.", "x9 yes at 0: "}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var got []string
			for _, d := range record(t, c.src, c.from, c.to, !c.rows).Decisions {
				say := map[bool]string{true: "yes", false: "no"}[d.Applied]
				got = append(got, fmt.Sprintf("%s %s at %s: %s", d.Rule.ID, say, d.At, d.Because))
				seen[d.Rule.ID+say] = true
				if want := code[d.Rule.ID]; d.Code.File != want.File || d.Code.Func != want.Func || d.Code.Line == 0 {
					t.Errorf("%s is recorded at %+v, and inspect/stages.json has %s :: %s", d.Rule.ID, d.Code, want.File, want.Func)
				}
				if d.Stopped || !d.Applied && d.Because == "" {
					t.Errorf("%+v", d)
				}
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("the decisions are\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(c.want, "\n  "))
			}
		})
	}
	first := &Recorder{}
	tree := buildTree(t, rows, list(a))
	if got := Compare(nil, tree, first); got != tree {
		t.Errorf("the first tree is %v", invariants.TreeToMap(got))
	}
	if d := first.Decisions; len(d) != 1 || d[0].Rule != NoCopy || d[0].At != "Page" || d[0].Code.Func != code["c0"].Func {
		t.Errorf("the decisions about the first tree are %+v", d)
	}
	seen["c0yes"] = true
	for _, r := range Rules {
		if !seen[r.ID+"yes"] || r.ID[0] == 'l' && !seen[r.ID+"no"] {
			t.Errorf("no case has rule %s in each of its answers", r.ID)
		}
	}
}

// TestRecorderSeesAStoppedRule gives the recorder a rule that says no where the
// change was necessary, as in #622.
func TestRecorderSeesAStoppedRule(t *testing.T) {
	keys := func(l ...string) (out []todo) {
		for _, k := range l {
			out = append(out, todo{ID: k})
		}
		return out
	}
	oldTree := buildTree(t, rows, page{List: keys("1", "2", "3")})
	TransitionToStreamMode(oldTree)
	listOf := func(n *TreeNode) *RangeData { return n.Dynamics[0].(*TreeNode).Range }
	rec := &Recorder{}
	rec.rows(RowsOrder, newList(listOf(oldTree), listOf(buildTree(t, rows, page{List: keys("3", "1")}))), false)
	rec.rows(RowsNew, newList(listOf(oldTree), listOf(buildTree(t, rows, page{List: keys("a", "b", "c", "d", "e", "f", strings.Repeat("g", 70))}))), false)
	want := []string{
		`Rows "3", "1" stay. Their new order is "3", "1". Row "2" is only in the old list.`,
		`Rows "a", "b", "c", "d", "e" and 2 more are not in the old list.`,
	}
	for i, d := range rec.Decisions {
		if !d.Stopped || d.Applied || d.Because != want[i] {
			t.Errorf("%+v, want Stopped, because %s", d, want[i])
		}
	}
}

func TestRecorderLimits(t *testing.T) {
	var l []todo
	for i := range 3000 {
		l = append(l, todo{ID: fmt.Sprint(i), Tags: []todo{{ID: "a", Text: "x"}}})
	}
	to := slices.Clone(l)
	for i := range to {
		to[i].Tags = []todo{{ID: "a", Text: "y"}}
	}
	to[0], to[1] = to[1], to[0]
	rec := record(t, nested, page{List: l}, page{List: to}, true)
	var rules []string
	for _, d := range rec.Decisions {
		if d.At == "0" {
			rules = append(rules, d.Rule.ID)
		}
	}
	if n := len(rec.Decisions); n > maxDecisions+len(rules) || rec.LeftOut < 3000 {
		t.Errorf("%d decisions, and %d left out", n, rec.LeftOut)
	}
	slices.Sort(rules)
	if got := strings.Join(rules, " "); got != "c4 j1 l1 l2 l3 l4 x9" {
		t.Errorf("the list has the rules %s", got)
	}

	var many []todo
	for i := range 10_000 {
		many = append(many, todo{ID: fmt.Sprint(i)})
	}
	var reason string
	for _, d := range record(t, rows, page{List: []todo{{ID: "old"}}}, page{List: many}, true).Decisions {
		if d.Rule == RowsNew {
			reason = d.Because
		}
	}
	if want := `Rows "0", "1", "2", "3", "4" and 9995 more are not in the old list.`; reason != want {
		t.Errorf("the reason for 10,000 new rows is %q, want %q", reason, want)
	}

	// The list in the last row goes in full. The reason stays, also when other
	// decisions about rows are left out.
	to[len(to)-1].Tags = []todo{{ID: "a"}, {ID: "a"}}
	rec = record(t, nested, page{List: l}, page{List: to}, true)
	i := slices.IndexFunc(rec.Decisions, func(d Decision) bool { return d.Rule == FullKeys })
	if rec.LeftOut == 0 || i < 0 || rec.Decisions[i].Because != `Two rows of the new list have the key "a".` {
		t.Errorf("%d left out, and the rule of the full inner list is decision %d", rec.LeftOut, i)
	}
}
