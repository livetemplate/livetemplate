package diff

import (
	"encoding/json"
	"strconv"
	"testing"

	"github.com/livetemplate/livetemplate/internal/build"
)

// changesOf is the entry that each benchmark calls. To compare with an older
// version, put this file there and change only this function.
func changesOf(oldTree, newTree *TreeNode) *TreeNode { return Compare(oldTree, newTree, nil) }

// createTreeNodeRangeTree is the tree of a list with a key, a name and a
// status in each row.
func createTreeNodeRangeTree(rows int) *build.TreeNode {
	items := make([]interface{}, rows)
	for i := range items {
		n := strconv.Itoa(i)
		items[i] = &build.TreeNode{Dynamics: []interface{}{"item-" + n, "Item " + n, "active"}}
	}
	return &build.TreeNode{Range: &build.RangeData{Items: items, Statics: []string{`<li data-key="`, `">`, ` - `, `</li>`}}}
}

func listPage(list *build.TreeNode) *build.TreeNode {
	return &build.TreeNode{Statics: []string{"<ul>", "</ul>"}, Dynamics: []interface{}{list}}
}

const statusSlot = 2

var listChanges = map[string]func(items []interface{}) []interface{}{
	"NoChange": func(items []interface{}) []interface{} { return items },
	"Append": func(items []interface{}) []interface{} {
		return append(items, createTreeNodeRangeTree(len(items) + 1).Range.Items[len(items)])
	},
	"Update": func(items []interface{}) []interface{} {
		items[len(items)/2].(*build.TreeNode).Dynamics[statusSlot] = "updated"
		return items
	},
	"Reorder": func(items []interface{}) []interface{} {
		items[0], items[len(items)-1] = items[len(items)-1], items[0]
		return items
	},
}

func benchmarkList(b *testing.B, rows int, change string, hashes bool, key func(string) string) {
	b.Helper()
	tree := func() *build.TreeNode {
		list := createTreeNodeRangeTree(rows)
		for _, item := range list.Range.Items {
			d := item.(*build.TreeNode).Dynamics
			d[0] = key(d[0].(string))
		}
		return list
	}
	oldTree, newList := listPage(tree()), tree()
	if hashes {
		TransitionToStreamMode(oldTree)
	}
	newList.Range.Items = listChanges[change](newList.Range.Items)
	newTree := listPage(newList)
	size, err := json.Marshal(changesOf(oldTree, newTree))
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		changesOf(oldTree, newTree)
	}
	b.ReportMetric(float64(len(size)), "wire-bytes")
}

// BenchmarkRangeDiff_Stream is a list whose server copy has a hash of each text.
func BenchmarkRangeDiff_Stream(b *testing.B) { benchmarkLists(b, true) }

// BenchmarkRangeDiff_Rows is a list whose server copy has the full rows.
func BenchmarkRangeDiff_Rows(b *testing.B) { benchmarkLists(b, false) }

func benchmarkLists(b *testing.B, hashes bool) {
	for _, change := range []string{"NoChange", "Append", "Update", "Reorder"} {
		for _, rows := range []int{10, 100, 1000, 10000} {
			b.Run(change+"/"+strconv.Itoa(rows), func(b *testing.B) {
				benchmarkList(b, rows, change, hashes, func(k string) string { return k })
			})
		}
	}
}

// BenchmarkRangeDiff_EscapedKeys is a list of 1,000 rows whose keys have a
// special character.
func BenchmarkRangeDiff_EscapedKeys(b *testing.B) {
	for _, change := range []string{"Update", "Reorder"} {
		b.Run(change, func(b *testing.B) {
			benchmarkList(b, 1000, change, true, func(k string) string { return "a&amp;b-" + k })
		})
	}
}

// BenchmarkComparePage is a page of 100 texts with one change.
func BenchmarkComparePage(b *testing.B) {
	page := func(last string) *build.TreeNode {
		n := &build.TreeNode{Statics: make([]string, 101), Dynamics: make([]interface{}, 100)}
		for i := range n.Dynamics {
			n.Dynamics[i] = "text " + strconv.Itoa(i)
		}
		n.Dynamics[99] = last
		return n
	}
	oldTree, newTree := page("a"), page("b")
	b.ReportAllocs()
	for b.Loop() {
		changesOf(oldTree, newTree)
	}
}
