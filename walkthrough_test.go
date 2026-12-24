package livetemplate_test

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"regexp"
	"testing"

	"github.com/livetemplate/livetemplate"
)

// TestWalkthroughMessages makes sure that the page for contributors shows the
// messages that its template really gives.
func TestWalkthroughMessages(t *testing.T) {
	doc, err := os.ReadFile("docs/guides/new-contributor-walkthrough.md")
	if err != nil {
		t.Fatal(err)
	}
	blocks := map[string][]string{}
	for _, m := range regexp.MustCompile("(?s)```(html|json)\n(.*?)\n```").FindAllStringSubmatch(string(doc), -1) {
		blocks[m[1]] = append(blocks[m[1]], m[2])
	}
	if len(blocks["html"]) != 1 || len(blocks["json"]) != 3 {
		t.Fatalf("the page has %d blocks of HTML and %d of JSON, want the template, the first tree, the action and the changes", len(blocks["html"]), len(blocks["json"]))
	}

	type task struct{ ID, Name, Status string }
	type state struct {
		Title string
		Tasks []task
	}
	tmpl, err := livetemplate.New("tasks", livetemplate.WithParseText(blocks["html"][0]))
	if err != nil {
		t.Fatal(err)
	}
	page := tmpl.NewPage()
	tasks := []task{{"t1", "Write docs", "done"}, {"t2", "Review PR", "open"}}
	for i, step := range []struct {
		state state
		want  string
	}{
		{state{"My tasks", tasks}, blocks["json"][0]},
		{state{"My tasks", append(tasks, task{"t3", "Deploy app", "open"})}, blocks["json"][2]},
	} {
		var out bytes.Buffer
		if err := page.Update(&out, step.state); err != nil {
			t.Fatal(err)
		}
		var got struct{ Tree any }
		var want any
		if err := json.Unmarshal(out.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(step.want), &want); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got.Tree, want) {
			t.Errorf("message %d is\n%s\nand the page shows\n%s", i+1, out.String(), step.want)
		}
	}
}
