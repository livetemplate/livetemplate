package build

import (
	"slices"
	"testing"

	"github.com/livetemplate/livetemplate/internal/jsonutil"
)

// TestWriteTree: static HTML that occurs more than once goes into the table S,
// also when it is in different arrays. The table has the order of the text, so
// the same tree always gives the same message.
func TestWriteTree(t *testing.T) {
	text := func(value string, parts ...string) *TreeNode {
		return &TreeNode{Statics: parts, Dynamics: []any{value}}
	}
	row := func(slot any) *TreeNode { return &TreeNode{Dynamics: []any{slot}} }
	for _, c := range []struct {
		name string
		tree *TreeNode
		want string
		html bool
	}{
		{"rows and operations", &TreeNode{Statics: []string{"<p>", "</p>"}, Dynamics: []any{
			&TreeNode{Range: &RangeData{Statics: []string{"", ""}, Items: []any{row(text("a", "<i>", "</i>")), row(text("b", "<i>", "</i>"))}}},
			[]any{[]any{"u", "k", map[string]any{"0": map[string]any{"0": "c", "s": []string{"<i>", "</i>"}}}}},
		}}, `{"0":{"d":[{"0":{"0":"a","s":0}},{"0":{"0":"b","s":0}}],"s":["",""]},"1":[["u","k",{"0":{"0":"c","s":0}}]],"S":[["\u003ci\u003e","\u003c/i\u003e"]],"s":["\u003cp\u003e","\u003c/p\u003e"]}`, true},
		{"nothing repeats", &TreeNode{Statics: []string{"p"}, Dynamics: []any{text("a", "i")}},
			`{"0":{"0":"a","s":["i"]},"s":["p"]}`, true},
		{"one text with two cuts", &TreeNode{Dynamics: []any{text("a", "ab", "c"), text("b", "a", "bc")}},
			`{"0":{"0":"a","s":["ab","c"]},"1":{"0":"b","s":["a","bc"]}}`, true},
		{"the root uses the table too", &TreeNode{Statics: []string{"b"}, Dynamics: []any{text("a", "b")}},
			`{"0":{"0":"a","s":0},"S":[["b"]],"s":0}`, true},
		{"the order of the table", &TreeNode{Dynamics: []any{[]any{[]any{"u", "k", map[string]any{
			"0": map[string]any{"s": []string{"y"}}, "1": map[string]any{"s": []string{"x"}},
			"2": map[string]any{"s": []string{"x"}}, "3": map[string]any{"s": []string{"y"}}}}}}},
			`{"0":[["u","k",{"0":{"s":1},"1":{"s":0},"2":{"s":0},"3":{"s":1}}]],"S":[["x"],["y"]]}`, true},
		{"no static HTML", &TreeNode{Dynamics: []any{"a"}}, `{"0":"a"}`, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			for range 20 {
				s := jsonutil.API.BorrowStream(nil)
				html := WriteTree(s, c.tree)
				got, err := string(s.Buffer()), s.Error
				jsonutil.API.ReturnStream(s)
				if err != nil || got != c.want || (html.Parts > 0) != c.html {
					t.Fatalf("got  %s, static HTML %v, error %v\nwant %s", got, html, err, c.want)
				}
			}
		})
	}
}

// TestAppendJSON: a node goes after the bytes that are there.
func TestAppendJSON(t *testing.T) {
	buf := slices.Grow([]byte("0:"), 100)
	got, err := (&TreeNode{Dynamics: []any{"a"}}).AppendJSON(buf)
	if err != nil || string(got) != `0:{"0":"a"}` {
		t.Errorf("got %s, error %v", got, err)
	}
}
