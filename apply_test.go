package livetemplate

import (
	"bytes"
	"html"
	"testing"

	"github.com/livetemplate/livetemplate/internal/fuzz/generators"
	"github.com/livetemplate/livetemplate/internal/send"
	"pgregory.net/rapid"
)

// TestApplyFixtures applies the messages of testdata/wire, each to the tree that
// the messages before it gave. The page of the last tree must be the page of
// html/template.
func TestApplyFixtures(t *testing.T) {
	n, ops := 0, map[string]int{}
	files := wireFiles(t)
	for _, f := range files {
		var shown any
		title := ""
		for i, s := range f.Steps {
			tree, outside, err := send.Decode([]byte(s.Message))
			if err != nil {
				t.Fatalf("%s, step %d: %v", f.Name, i+1, err)
			}
			countOps(tree, ops)
			if shown, err = send.Apply(shown, tree); err != nil {
				t.Errorf("%s, step %d: %v", f.Name, i+1, err)
				break
			}
			if outside.Title != nil {
				title = *outside.Title
			}
			got, err := treeHTML([]byte(`{"tree":` + jsonOf(t, shown) + `}`))
			if err != nil {
				t.Fatal(err)
			}
			if got != s.HTML {
				t.Errorf("%s, step %d\ngot  %s\nwant %s", f.Name, i+1, got, s.HTML)
			}
			if want := html.UnescapeString(s.Title); title != want {
				t.Errorf("%s, step %d: the title is %q, want %q", f.Name, i+1, title, want)
			}
			n++
		}
	}
	t.Logf("%d messages of %d files, with the operations %v", n, len(files), ops)
}

func countOps(v any, n map[string]int) {
	switch v := v.(type) {
	case map[string]any:
		for k, e := range v {
			if k != "s" && k != "m" && k != "d" {
				if ops, ok := e.([]any); ok {
					for _, o := range ops {
						n[o.([]any)[0].(string)]++
					}
				} else if m, ok := e.(map[string]any); ok && m["d"] != nil {
					n["full list"]++
				}
			}
			countOps(e, n)
		}
	case []any:
		for _, e := range v {
			countOps(e, n)
		}
	}
}

// TestApplyRandom does the same for random templates. The tree must be the one
// that a new page gets for the same state.
func TestApplyRandom(t *testing.T) {
	updates, ops := 0, map[string]int{}
	rapid.Check(t, func(rt *rapid.T) {
		c := generators.GenUpdateCase().Draw(rt, "case")
		tmpl, err := New("page", WithFuncs(generators.UpdateFuncs), WithParseText(c.Template))
		if err != nil {
			rt.Fatal(err)
		}
		live := tmpl.NewPage()
		var shown any
		for i, state := range c.States {
			var fresh bytes.Buffer
			if err := tmpl.NewPage().Update(&fresh, state); err != nil {
				rt.Fatal(err)
			}
			message, err := live.update(state, nil, send.Cause{Reply: &ResponseMetadata{Success: true}}, nil)
			if err != nil {
				rt.Fatal(err)
			}
			tree, _, err := send.Decode(message)
			if err != nil {
				rt.Fatal(err)
			}
			countOps(tree, ops)
			next, err := send.Apply(shown, tree)
			if err != nil {
				rt.Fatalf("update %d: %v\n%s\n%s", i, err, message, foundJSON(c, i))
			}
			want, _, _ := send.Decode(fresh.Bytes())
			if d := send.Same(next, want); d != nil {
				rt.Fatalf("update %d: %+v\n%s\nold  %s\ngot  %s\nwant %s\n%s", i, d, message, mustJSON(shown), mustJSON(next), fresh.String(), foundJSON(c, i))
			}
			shown = next
			if i > 0 {
				updates++
			}
		}
	})
	t.Logf("%d updates, with the operations %v", updates, ops)
}
