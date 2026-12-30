package diff

import (
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/livetemplate/livetemplate/internal/build"
)

// randomPage makes pages of one template: texts, blocks with two sides, and lists whose rows
// can have lists. Many texts are long, and many of these have the same length.
type randomPage struct{ *rand.Rand }

func (r randomPage) text() string {
	letter := string(rune('a' + r.IntN(3)))
	return strings.Repeat(letter, []int{0, 1, build.LongText, build.LongText + 1, 1000}[r.IntN(5)])
}

func (r randomPage) part(depth int) *TreeNode {
	if r.IntN(3) == 0 {
		return &TreeNode{Statics: []string{"<i>", "</i>"}, Dynamics: []any{r.text()}}
	}
	n := &TreeNode{Statics: []string{"<p>", "</p>", "", "", ""}, Dynamics: []any{r.text(), r.text(), "", ""}}
	if depth > 0 {
		n.Dynamics[2], n.Dynamics[3] = r.part(depth-1), r.list(depth-1)
	}
	return n
}

func (r randomPage) list(depth int) *TreeNode {
	statics := []string{`<li data-key="`, `">`, `</li>`}
	list := &TreeNode{Range: build.NewRangeData([]any{}, statics)}
	for _, key := range r.Perm(4)[:r.IntN(5)] {
		k := string(rune('0' + key))
		var inside any = r.text()
		if depth > 0 {
			inside = r.part(depth - 1)
		}
		list.Range.Items = append(list.Range.Items, &TreeNode{Statics: statics, AutoKey: k, Dynamics: []any{k, inside}})
		list.Range.Keys = append(list.Range.Keys, k)
	}
	return list
}

// change changes some texts of a page in place.
func (r randomPage) change(n *TreeNode) {
	for i, v := range n.Dynamics {
		if part, ok := v.(*TreeNode); ok {
			r.change(part)
		} else if v != "" && r.IntN(8) == 0 && (n.Range == nil && n.AutoKey == "" || i > 0) {
			n.Dynamics[i] = r.text()
		}
	}
	if n.Range != nil {
		for _, row := range n.Range.Items {
			r.change(row.(*TreeNode))
		}
	}
}

func cloned(n *TreeNode) *TreeNode {
	c := *n
	c.Dynamics = clonedAll(n.Dynamics)
	if n.Range != nil {
		list := *n.Range
		list.Next, list.Items = nil, clonedAll(list.Items)
		c.Range = &list
	}
	return &c
}

func clonedAll(values []any) []any {
	out := make([]any, len(values))
	for i, v := range values {
		if part, ok := v.(*TreeNode); ok {
			v = cloned(part)
		}
		out[i] = v
	}
	return out
}

func inJSON(t *testing.T, n *TreeNode) string {
	t.Helper()
	b, err := n.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func longTexts(values []any) (n int) {
	for _, v := range values {
		switch v := v.(type) {
		case string:
			if len(v) > build.LongText {
				n++
			}
		case *TreeNode:
			n += longTexts(v.Dynamics)
			if v.Range != nil {
				n += longTexts(v.Range.Items)
			}
		}
	}
	return n
}

// TestCopyWithSums: a copy with sums gives the same changes as the full old page, over many
// updates in a row, and it has no long text.
func TestCopyWithSums(t *testing.T) {
	for run := range uint64(300) {
		r := randomPage{rand.New(rand.NewPCG(run, 1))}
		full := &TreeNode{Statics: []string{"", "", ""}, Dynamics: []any{r.part(3), r.text()}}
		kept := Retain(cloned(full))
		for update := range 30 {
			next := cloned(full)
			if r.IntN(6) == 0 {
				next.Dynamics[0] = r.part(3)
			} else {
				r.change(next)
			}
			// The lists of both copies are small, so only the sums can make a difference.
			old := cloned(full)
			TransitionToStreamMode(old)
			want := inJSON(t, Compare(old, cloned(next), nil))
			built := cloned(next)
			changes := Compare(kept, built, nil)
			if got := inJSON(t, changes); got != want {
				t.Fatalf("run %d, update %d:\n got %s\nwant %s", run, update, got, want)
			}
			if changes.HasDynamics() {
				kept = Retain(built)
			}
			if n := longTexts(kept.Dynamics); n > 0 {
				t.Fatalf("run %d, update %d: the copy has %d long texts", run, update, n)
			}
			full = next
		}
	}
}

// TestRetainLeavesTheRows: a record of the update still has the rows with their texts.
func TestRetainLeavesTheRows(t *testing.T) {
	long := strings.Repeat("x", 500)
	inner := &TreeNode{Range: build.NewRangeData([]any{&TreeNode{Statics: []string{"", ""}, Dynamics: []any{long}}}, nil)}
	row := &TreeNode{Statics: []string{"", "", ""}, Dynamics: []any{long, inner}}
	list := &TreeNode{Range: build.NewRangeData([]any{row}, nil)}
	list.Range.Keys = []string{"a"}
	page := &TreeNode{Statics: []string{"", ""}, Dynamics: []any{list}}
	items := list.Range.Items

	kept := Retain(page)

	if n := longTexts(kept.Dynamics); n != 0 {
		t.Errorf("the copy has %d long texts", n)
	}
	if n := longTexts(items); n != 2 {
		t.Errorf("the rows have %d of their 2 long texts", n)
	}
}

// TestHashOfASum: a row that the server copy had in full can get into a small list. It has
// the hash that the same row gets from its texts, so the row does not count as changed.
func TestHashOfASum(t *testing.T) {
	row := &TreeNode{Statics: []string{"", "", ""}, Dynamics: []any{"a", strings.Repeat("x", 500)}}
	kept := row.WithSums()
	if longTexts(kept.Dynamics) != 0 || longTexts(row.Dynamics) != 1 {
		t.Fatalf("the copy is %+v, and the row %+v", kept, row)
	}
	if rowHash(kept) != rowHash(row) {
		t.Error("the row has another hash with a sum")
	}
	if textHash(kept.Dynamics[1]) != textHash(row.Dynamics[1]) {
		t.Error("the text has another hash than its sum")
	}
	other := &TreeNode{Statics: row.Statics, Dynamics: []any{"a", strings.Repeat("y", 500)}}
	if rowHash(other) == rowHash(row) {
		t.Error("two rows with other long texts have one hash")
	}
}

// TestNoLongTextNoCopy: a page without a long text costs no memory for sums.
func TestNoLongTextNoCopy(t *testing.T) {
	page := &TreeNode{Statics: []string{"", "", ""}, Dynamics: []any{"a", &TreeNode{Range: build.NewRangeData([]any{&TreeNode{Dynamics: []any{"b"}}}, nil)}}}
	if n := testing.AllocsPerRun(100, func() { page = page.WithSums() }); n > 0 {
		t.Errorf("a page without a long text has %v allocations", n)
	}
}

func BenchmarkLongTexts(b *testing.B) {
	text := strings.Repeat("The quick brown fox. ", 5000)
	page := func(n string) *TreeNode {
		p := &TreeNode{Statics: []string{"", "", ""}, Dynamics: []any{text, n}}
		for range 5 {
			p = &TreeNode{Statics: []string{"", ""}, Dynamics: []any{p}}
		}
		return p
	}
	kept := Retain(page("0"))
	for i := 0; b.Loop(); i++ {
		n := page(string(rune('0' + i%7)))
		changes := Compare(kept, n, nil)
		if changes.HasDynamics() {
			kept = Retain(n)
		}
	}
}
