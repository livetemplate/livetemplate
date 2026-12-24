package send

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/livetemplate/livetemplate/inspect"
)

// TestSizesAddUp divides each message of testdata/wire. The parts of a slot add
// up to its value.
func TestSizesAddUp(t *testing.T) {
	files, err := filepath.Glob("../../testdata/wire/*.json")
	if err != nil || len(files) < 20 {
		t.Fatalf("%d files, %v", len(files), err)
	}
	messages := 0
	for _, file := range files {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var saved struct{ Steps []struct{ Message string } }
		if err := json.Unmarshal(b, &saved); err != nil {
			t.Fatal(err)
		}
		for i, step := range saved.Steps {
			messages++
			sizes, unchanged, _ := Sizes([]byte(step.Message), nil)
			sum := 0
			for _, s := range sizes {
				sum += s.Bytes
				if s.Bytes <= 0 {
					t.Errorf("%s, step %d: %+v", file, i+1, s)
				}
			}
			if sum != len(step.Message) || unchanged != 0 {
				t.Errorf("%s, step %d: the sizes add up to %d, and the message has %d bytes: %+v", file, i+1, sum, len(step.Message), sizes)
			}
		}
	}
	if messages < 50 {
		t.Errorf("only %d messages", messages)
	}
}

func TestUnchangedBytes(t *testing.T) {
	const (
		rows  = `{"s":["<ul>","</ul>"],"0":{"d":[{"0":"a","1":"one"},{"0":"b","1":"two"}],"m":{"idKey":"0"},"s":["<li key=\"","\">","</li>"]}}`
		page  = `{"s":["<b>","</b><i>","</i>"],"0":"x","1":{"s":["<u>","</u>"],"0":"y"}}`
		noKey = `{"s":["<ul>","</ul>"],"0":{"d":[{"0":"one"},{"0":"two","_k":"b"}],"m":{"idKey":"_k"},"s":["<li>","</li>"]}}`
		lists = `{"s":["<ul>","</ul>"],"0":{"d":[{"0":"a","1":{"d":[{"0":"b","1":"two"}],"m":{"idKey":"0"}}}],"m":{"idKey":"0"}}}`
	)
	for _, c := range []struct {
		name, old, tree string
		want            []inspect.Size
		unchanged       int
	}{
		{"no old copy", ``, page, []inspect.Size{{At: "0", Label: "changes", Bytes: 3}, {At: "1", Label: "changes", Bytes: 48}, {Label: "page HTML", Bytes: 64}, {Label: "the rest", Bytes: 25}}, 0},
		{"a text", page, `{"0":"z"}`, []inspect.Size{{At: "0", Label: "changes", Bytes: 3}, {Label: "the rest", Bytes: 15}}, 0},
		{"a value in a part", page, `{"1":{"0":"z"}}`, []inspect.Size{{At: "1.0", Label: "changes", Bytes: 3}, {Label: "the rest", Bytes: 21}}, 0},
		{"a row with all its values", rows, `{"0":[["u","b",{"1":"two","2":"new"}]]}`, []inspect.Size{{At: "0", Label: "changes", Bytes: 23}, {At: "0", Label: "did not change", Bytes: 10}, {Label: "the rest", Bytes: 15}}, 10},
		{"a full list for one new row", rows, `{"0":{"d":[{"0":"a","1":"one"},{"0":"b","1":"two"},{"0":"c","1":"new"}],"m":{"idKey":"0"},"s":["<li key=\"","\">","</li>"]}}`,
			[]inspect.Size{{At: "0", Label: "changes", Bytes: 65}, {At: "0", Label: "did not change", Bytes: 73}, {Label: "the rest", Bytes: 15}}, 73},
		{"a part again, for its new HTML", page, `{"1":{"s":["<em>","</em>"],"0":"y"}}`, []inspect.Size{{At: "1", Label: "changes", Bytes: 42}, {At: "1", Label: "did not change", Bytes: 8}, {Label: "the rest", Bytes: 15}}, 8},
		{"the full page again", page, page, []inspect.Size{{At: "0", Label: "did not change", Bytes: 3}, {At: "1", Label: "did not change", Bytes: 48}, {Label: "page HTML", Bytes: 64}, {Label: "the rest", Bytes: 25}}, 115},
		{"HTML that the message has one time", rows, `{"0":{"d":[],"m":{"idKey":"0"},"s":0},"1":{"s":0},"S":[["<li key=\"","\">","</li>"]]}`,
			[]inspect.Size{{At: "0", Label: "changes", Bytes: 26}, {At: "0", Label: "did not change", Bytes: 6}, {At: "1", Label: "changes", Bytes: 7}, {Label: "table of static HTML", Bytes: 50}, {Label: "the rest", Bytes: 25}}, 54},
		{"a row with an empty key", noKey, `{"0":{"d":[{"0":"one"}],"m":{"idKey":"_k"},"s":["<li>","</li>"]}}`,
			[]inspect.Size{{At: "0", Label: "changes", Bytes: 28}, {At: "0", Label: "did not change", Bytes: 51}, {Label: "the rest", Bytes: 15}}, 51},
		{"a list in a row", lists, `{"0":{"d":[{"0":"a","1":{"d":[{"0":"b","1":"two"}],"m":{"idKey":"0"}}},{"0":"c"}],"m":{"idKey":"0"}}}`,
			[]inspect.Size{{At: "0", Label: "changes", Bytes: 85}, {At: "0", Label: "did not change", Bytes: 10}, {Label: "the rest", Bytes: 15}}, 10},
	} {
		t.Run(c.name, func(t *testing.T) {
			var tree any
			if err := json.Unmarshal([]byte(c.tree), &tree); err != nil {
				t.Fatal(err)
			}
			b, err := json.Marshal(tree)
			if err != nil {
				t.Fatal(err)
			}
			got, unchanged, _ := Sizes([]byte(`{"tree":`+string(b)+`}`), []byte(c.old))
			if !reflect.DeepEqual(got, c.want) || unchanged != c.unchanged {
				t.Errorf("%d bytes did not change, and the sizes are\n  %+v\nwant %d and\n  %+v", unchanged, got, c.unchanged, c.want)
			}
		})
	}
}
