package livetemplate

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"html/template"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
	"github.com/livetemplate/livetemplate/internal/send"
)

// The files in testdata/wire hold real updates: the text that a live handler
// sent, and the page that html/template makes from the same state. The client
// applies them to a page (tests/wire-fixtures.test.ts in the client repo), and
// so does Chrome (e2e/inspect).
//
//	go test -run TestWireFixtures .           compares the messages with the files
//	go test -run TestWireFixtures . -update   writes the files

var updateWire = flag.Bool("update", false, "write testdata/wire")

const wireDir = "testdata/wire"

// clientWire is the format number in the saved updates. It is the one of the client that belongs
// to this commit. When the client reads format 5, remove it, and write the files again.
const clientWire = 4

type wireFile struct {
	Name     string         `json:"name"`
	Template string         `json:"template"`
	Steps    []wireFileStep `json:"steps"`
}

type wireFileStep struct {
	State   json.RawMessage `json:"state"`
	Message string          `json:"message"`
	// HTML is the content of the live part of the page: the whole output for a
	// fragment, and the content of <body> for a full page.
	HTML string `json:"html"`
	// Title is the content of <title>, as HTML.
	Title string `json:"title,omitempty"`
	// InPlace says that the client must write only the rows of a list that changed.
	InPlace bool `json:"inPlace,omitempty"`
}

// wireFiles reads all files of testdata/wire.
func wireFiles(t *testing.T) (files []wireFile) {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(wireDir, "*.json"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no file in %s: %v", wireDir, err)
	}
	for _, path := range paths {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var f wireFile
		if err := json.Unmarshal(b, &f); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		files = append(files, f)
	}
	return files
}

// wireCase is a case with the type of its states erased. A case with a typed
// value needs its own struct, because the live handler copies the state
// through JSON, and any loses the type.
type wireCase struct {
	name string
	run  func(t *testing.T) wireFile
}

type wireStep[T any] struct {
	state   T
	inPlace bool
}

// page is a step after which the client can compare the whole page. After
// inRows it must change only rows.
func page[T any](state T) wireStep[T]   { return wireStep[T]{state: state} }
func inRows[T any](state T) wireStep[T] { return wireStep[T]{state: state, inPlace: true} }

func newWireCase[T any](name, tmpl string, steps ...wireStep[T]) wireCase {
	return wireCase{name, func(t *testing.T) wireFile { return serveWireCase(t, name, tmpl, steps) }}
}

// wireCtrl has the states of a case. The action Next goes to state n.
type wireCtrl[T any] struct{ states []T }

func (c *wireCtrl[T]) Next(_ T, ctx *Context) (T, error) { return c.states[ctx.GetInt("n")], nil }

func serveWireCase[T any](t *testing.T, name, text string, steps []wireStep[T]) wireFile {
	t.Helper()
	ctrl := &wireCtrl[T]{}
	for _, s := range steps {
		ctrl.states = append(ctrl.states, s.state)
	}
	tmpl, err := New("page", WithParseText(text), WithPermissiveOriginCheck())
	if err != nil {
		t.Fatal(err)
	}
	initial := steps[0].state
	srv := httptest.NewServer(tmpl.Handle(ctrl, AsState(&initial)))
	defer srv.Close()
	ws, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	frames := wsFrameReader(t, ws)

	std := template.Must(template.New("page").Parse(text))
	file := wireFile{Name: name, Template: text}
	for i, s := range steps {
		if i > 0 {
			sendText(t, ws, fmt.Sprintf(`{"action":"next","data":{"n":%d}}`, i))
		}
		state, err := json.Marshal(s.state)
		if err != nil {
			t.Fatal(err)
		}
		message := strings.Replace(waitFrame(t, frames), fmt.Sprintf(`"wire":%d`, send.Wire), fmt.Sprintf(`"wire":%d`, clientWire), 1)
		step := wireFileStep{State: state, Message: message, InPlace: s.inPlace}
		step.HTML, step.Title = wirePage(t, std, s.state)
		file.Steps = append(file.Steps, step)
	}
	return file
}

// wirePage is html/template's page for state: the live part, and the title.
func wirePage(t *testing.T, std *template.Template, state any) (html, title string) {
	t.Helper()
	var b strings.Builder
	if err := std.Execute(&b, state); err != nil {
		t.Fatal(err)
	}
	html = b.String()
	if _, body, ok := strings.Cut(html, "<body>"); ok {
		_, title, _ = strings.Cut(html, "<title>")
		title, _, _ = strings.Cut(title, "</title>")
		html, _, _ = strings.Cut(body, "</body>")
	}
	return html, title
}

// foundCase reads a case that the random test found. Its states are maps, and
// its name is the name of the file.
func foundCase(t *testing.T, path string) wireCase {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var file wireFile
	if err := json.Unmarshal(b, &file); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	var steps []wireStep[map[string]any]
	for _, s := range file.Steps {
		var state map[string]any
		if err := json.Unmarshal(s.State, &state); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		steps = append(steps, wireStep[map[string]any]{state, s.InPlace})
	}
	return newWireCase(strings.TrimSuffix(filepath.Base(path), ".json"), file.Template, steps...)
}

// compareWithFile compares got with a file of testdata, or writes it there with -update.
func compareWithFile(t *testing.T, path string, got []byte) {
	t.Helper()
	if *updateWire {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	if want, err := os.ReadFile(path); err != nil || !bytes.Equal(got, want) {
		t.Errorf("%s differs (%v). If the change of the messages is wanted, run go test -run %s . -update\ngot:\n%s\nwant:\n%s", path, err, t.Name(), got, want)
	}
}

func asSavedJSON(t *testing.T, v any) []byte {
	t.Helper()
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestWireFixtures(t *testing.T) {
	cases := wireCases()
	files, err := filepath.Glob(filepath.Join(wireDir, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range files {
		if strings.HasPrefix(filepath.Base(path), "found-") {
			cases = append(cases, foundCase(t, path))
		}
	}
	names := map[string]bool{}
	for _, c := range cases {
		if names[c.name+".json"] {
			t.Errorf("two cases have the name %q", c.name)
		}
		names[c.name+".json"] = true
		t.Run(c.name, func(t *testing.T) {
			compareWithFile(t, filepath.Join(wireDir, c.name+".json"), asSavedJSON(t, c.run(t)))
		})
	}
	for _, path := range files {
		if !names[filepath.Base(path)] {
			t.Errorf("no case writes %s", path)
		}
	}
}

type (
	wireRows   struct{ A []string }
	wireTwo    struct{ A, B []string }
	wireMarkup struct{ A []template.HTML }
	wireRow    struct {
		ID, Text string
		Done     bool
	}
	wireTable  struct{ Rows []wireRow }
	wireNested struct{ Groups []wireNestedGroup }

	wireNestedGroup struct {
		ID    string
		Items []string
	}
	wireSwitch struct {
		Grid bool
		A    []string
	}
	wireCount struct {
		N    int
		Name string
	}
)

func rows(a ...string) wireRows { return wireRows{A: a} }

func wireCases() []wireCase {
	const list = `<ul>{{range .A}}<li data-key="{{.}}">{{.}}</li>{{end}}</ul>`
	todo := func(todos ...inspectTodo) inspectState { return inspectState{Title: "Today", Todos: todos} }
	docs, review, ship := inspectTodo{1, "Write docs", false}, inspectTodo{2, "Review PR", false}, inspectTodo{3, "Ship it", false}
	reviewed := inspectTodo{2, "Review PR", true}
	_, body, _ := strings.Cut(inspectTemplate, "<body>")
	body, _, _ = strings.Cut(body, "<script")

	table := func(ids ...string) wireTable {
		text := map[string]string{"a": "1", "b&c": "2", `d"e`: "3", "f'g": "4", "h<i": "5", "j+k": "6", "x>y": "7", "b&c new": "new"}
		var t wireTable
		for _, id := range ids {
			t.Rows = append(t.Rows, wireRow{ID: strings.TrimSuffix(id, " new"), Text: text[id]})
		}
		return t
	}
	specialKeys := func(name, key string) wireCase {
		return newWireCase(name, `<ul>{{range .Rows}}<li data-key="`+key+`">{{.Text}}</li>{{end}}</ul>`,
			page(table("a", "b&c", `d"e`, "f'g", "h<i", "j+k")),
			inRows(table("j+k", "h<i", "f'g", `d"e`, "b&c", "a")),
			inRows(table("j+k", "h<i", "f'g", `d"e`, "b&c new", "a")),
			inRows(table("j+k", "h<i", "x>y", "f'g", `d"e`, "b&c new", "a")),
			inRows(table("j+k", "h<i", "x>y", "f'g", `d"e`, "a")))
	}
	noID := []wireStep[wireTable]{
		page(wireTable{[]wireRow{{Text: "draft"}, {ID: "a&b", Text: "1"}, {ID: "b", Text: "2"}}}),
		inRows(wireTable{[]wireRow{{ID: "b", Text: "2"}, {ID: "a&b", Text: "1"}, {Text: "draft"}}}),
		inRows(wireTable{[]wireRow{{ID: "b", Text: "new"}, {ID: "a&b", Text: "1"}, {Text: "draft 2"}}}),
		inRows(wireTable{[]wireRow{{ID: "b", Text: "new"}, {Text: "draft 2"}}}),
	}

	return []wireCase{
		// The app of the inspect tool, with the five updates of its recording.
		newWireCase("todo", body,
			page(todo(docs, review)), inRows(todo(docs, review, ship)), inRows(todo(docs, reviewed, ship)),
			inRows(todo(ship, docs)), page(todo())),
		newWireCase("range-else", `<ul>{{range .A}}<li data-key="{{.}}">{{.}}</li>{{else}}<li>nothing</li>{{end}}</ul>`,
			page(rows()), page(rows("a")), inRows(rows("a", "b")), page(rows()), page(rows("b", "c"))),
		specialKeys("quoted-keys", "{{.ID}}"),
		specialKeys("composite-key", "row-{{.ID}}"), // _k has the key as written
		newWireCase("keyless", `<ul>{{range .Rows}}<li>{{.Text}}{{if .Done}} <b>done</b>{{end}}</li>{{end}}</ul>`,
			page(wireTable{[]wireRow{{Text: "one"}, {Text: "two"}}}), page(wireTable{[]wireRow{{Text: "one"}, {Text: "two"}, {Text: "three"}}}),
			page(wireTable{[]wireRow{{Text: "one"}, {Text: "two", Done: true}, {Text: "three"}}}), page(wireTable{[]wireRow{{Text: "three"}, {Text: "one"}}})),
		newWireCase("only-a-list", `{{range .A}}<p data-key="{{.}}">{{.}}</p>{{end}}`,
			page(rows("a", "b")), inRows(rows("b", "a")), inRows(rows("b", "a", "c")), inRows(rows("c")), inRows(rows())),
		newWireCase("nested-lists", `<main>{{range .Groups}}<section data-key="{{.ID}}"><h2>{{.ID}}</h2><ul>{{range .Items}}<li data-key="{{.}}">{{.}}</li>{{end}}</ul></section>{{end}}</main>`,
			page(wireNested{[]wireNestedGroup{{"g1", []string{"a", "b"}}, {"g2", []string{"c"}}}}),
			page(wireNested{[]wireNestedGroup{{"g1", []string{"b", "a"}}, {"g2", []string{"c", "d"}}}}),
			page(wireNested{[]wireNestedGroup{{"g2", []string{"c", "d"}}, {"g1", []string{"b"}}}}),
			page(wireNested{[]wireNestedGroup{{"g2", nil}}})),
		// #623: one update removes a row and moves another.
		newWireCase("order-and-remove", list,
			page(rows("a", "b", "c", "d")), inRows(rows("d", "a", "c")), inRows(rows("c", "e", "d"))),
		// Keys that Go and the browser decode in a different way.
		newWireCase("odd-keys", `<ul>{{range .A}}<li data-key="{{.}}">x</li>{{end}}</ul>`,
			page(rows("a", "&amp;", "b\rc", "d\x00e", "/u?a=1&reg=2")), inRows(rows("/u?a=1&reg=2", "d\x00e", "b\rc", "&amp;", "a")), inRows(rows("/u?a=1&reg=2", "&amp;", "a"))),
		// A row that is not saved has no ID.
		newWireCase("empty-key", `<ul>{{range .Rows}}<li data-key="{{.ID}}">{{.Text}}</li>{{end}}</ul>`, noID...),
		newWireCase("empty-key-in-if", `<ul>{{range .Rows}}<li data-key="{{if .ID}}{{.ID}}{{end}}">{{.Text}}</li>{{end}}</ul>`, noID...),
		// Core cannot send this key, so it sends a hash of the row.
		newWireCase("list-in-a-key", `<ul>{{range .Groups}}<li data-key="{{range .Items}}{{.}}{{end}}">{{.ID}}</li>{{end}}</ul>`,
			page(wireNested{[]wireNestedGroup{{"g1", []string{"a", "b"}}, {"g2", []string{"c"}}}}),
			page(wireNested{[]wireNestedGroup{{"g2", []string{"c"}}, {"g1", []string{"a", "b"}}}}),
			page(wireNested{[]wireNestedGroup{{"g2", []string{"c", "d"}}}})),
		// A browser reads the carriage return as a line feed, so two keys are one.
		newWireCase("merged-keys", `<ul>{{range .Rows}}<li data-key="{{.ID}}">{{.Text}}</li>{{end}}</ul>`,
			page(wireTable{[]wireRow{{ID: "a", Text: "1"}, {ID: "x\ny", Text: "2"}, {ID: "x\ry", Text: "3"}}}),
			page(wireTable{[]wireRow{{ID: "x\ry", Text: "3"}, {ID: "x\ny", Text: "2"}, {ID: "a", Text: "1"}}}),
			page(wireTable{[]wireRow{{ID: "x\ny", Text: "2"}, {ID: "a", Text: "1"}}}),
			page(wireTable{[]wireRow{{ID: "x\ny", Text: "2"}, {ID: "a", Text: "1"}, {ID: "x\ry", Text: "4"}}})),
		newWireCase("typed-keys", `<ul>{{range .A}}<li data-key="{{.}}">x</li>{{end}}</ul>`,
			page(wireMarkup{[]template.HTML{"a", "1&notes", "x<b>y</b>&amp;"}}), inRows(wireMarkup{[]template.HTML{"x<b>y</b>&amp;", "1&notes", "a"}}), inRows(wireMarkup{[]template.HTML{"x<b>y</b>&amp;", "a"}})),
		// The page has each key two times.
		newWireCase("two-lists-same-keys", `<div><ul>{{range .A}}<li data-key="{{.}}">{{.}}</li>{{end}}</ul><ol>{{range .B}}<li data-key="{{.}}">{{.}}</li>{{end}}</ol></div>`,
			page(wireTwo{[]string{"a&b", "z"}, []string{"a&b", "z"}}), inRows(wireTwo{[]string{"z", "a&b"}, []string{"a&b", "z"}}), inRows(wireTwo{[]string{"z", "a&b"}, []string{"z", "a&b"}})),
		// #628: two lists with the same rows, and only one of them in the slot.
		newWireCase("two-lists-one-slot", `<div>{{if .Grid}}{{range .A}}<b data-key="{{.}}">{{.}}</b>{{end}}{{else}}{{range .A}}<i data-key="{{.}}">{{.}}</i>{{end}}{{end}}</div>`,
			page(wireSwitch{true, []string{"a", "b"}}), page(wireSwitch{false, []string{"a", "b"}}), inRows(wireSwitch{false, []string{"b", "a"}}), page(wireSwitch{true, []string{"b", "a", "c"}})),
		// One message changes two lists.
		newWireCase("two-lists", `<div><ul>{{range .A}}<li data-key="{{.}}">{{.}}</li>{{end}}</ul><ol>{{range .B}}<li data-key="{{.}}">{{.}}</li>{{end}}</ol></div>`,
			page(wireTwo{[]string{"a", "b"}, []string{"x", "y", "z"}}), inRows(wireTwo{[]string{"b", "a"}, []string{"z", "x"}}), inRows(wireTwo{[]string{"b"}, []string{"z", "x", "y"}})),
		newWireCase("if-else-nodes", `<div>{{if .N}}<p>{{.N}} of {{.Name}}</p>{{else}}<em>no {{.Name}}</em>{{end}}</div>`,
			page(wireCount{0, "tea"}), page(wireCount{2, "tea"}), page(wireCount{2, "a & b"}), page(wireCount{0, `"x" <y>`})),
		// The same static parts come more than one time, so core sends them in a table.
		newWireCase("statics-table", `<div>{{if .Grid}}<b class="cell">{{len .A}}</b>{{end}}{{if .Grid}}<b class="cell">{{len .A}}</b>{{end}}<ul>{{range .A}}<li data-key="{{.}}">{{if $.Grid}}<b class="cell">{{.}}</b>{{end}}</li>{{end}}</ul></div>`,
			page(wireSwitch{false, []string{"a", "b"}}), inRows(wireSwitch{true, []string{"a", "b"}}), inRows(wireSwitch{true, []string{"b", "a", "c"}})),
		// Each row has its own text after its element.
		newWireCase("rows-with-their-own-text", `<p>{{range .Rows}}<b data-key="{{.ID}}">{{.Text}}</b>{{if .Done}}, {{else}} and {{end}}{{end}}</p>`,
			page(wireTable{[]wireRow{{"a", "1", true}, {"b", "2", false}, {"c", "3", true}, {"d", "4", false}}}),
			inRows(wireTable{[]wireRow{{"a", "1", true}, {"b", "2", true}, {"c", "3", true}, {"d", "4", false}}}),
			inRows(wireTable{[]wireRow{{"d", "4", false}, {"a", "1", true}, {"b", "2", true}, {"c", "3", true}, {"e", "5", true}}}),
			inRows(wireTable{[]wireRow{{"d", "4", false}, {"b", "2", true}, {"c", "3", true}}})),
		// The <div> ends the <p> around the list, so a row is not one element.
		newWireCase("a-block-in-a-paragraph", `<p>{{range .Rows}}<span data-key="{{.ID}}"><div>{{.Text}}</div></span>{{end}}</p>`,
			page(wireTable{[]wireRow{{"a", "1", true}, {"b", "2", true}, {"c", "3", true}}}),
			page(wireTable{[]wireRow{{"a", "1", true}, {"b", "new", true}, {"c", "3", true}}}),
			page(wireTable{[]wireRow{{"c", "3", true}, {"b", "new", true}}})),
		// Browsers of different age keep different elements in a <select>.
		newWireCase("elements-in-a-select", `<select>{{range .A}}<option>{{.}}</option>{{end}}</select><p>{{len .A}}</p>`,
			page(wireMarkup{[]template.HTML{"a", "<b>b</b>", "<div>c</div>", "d"}}),
			page(wireMarkup{[]template.HTML{"a", "<b>b</b>", "<div>c</div>", "<svg><g/></svg>", "d"}}),
			page(wireMarkup{[]template.HTML{"a", "<b>b</b>", "<input>", "d", "e"}}),
			page(wireMarkup{[]template.HTML{"a", "<b>b</b>", "<input>", "new", "e"}}),
			page(wireMarkup{[]template.HTML{"a", "x", "<hr>", "new", "e"}}),
			page(wireMarkup{[]template.HTML{"a", "x", "<textarea>t</textarea>", "e", "new"}}),
			page(wireMarkup{[]template.HTML{"e", "new", "a"}})),
		newWireCase("counter", `<p>Count: {{.N}}</p><button name="next">{{.Name}}</button>`,
			page(wireCount{0, "Add"}), page(wireCount{1, "Add"}), page(wireCount{1, "<Add>"})),
		newWireCase("title", `<!DOCTYPE html><html><head><title>{{.Name}} ({{.N}})</title></head><body><p>{{.N}}</p></body></html>`,
			page(wireCount{1, "Inbox"}), page(wireCount{2, "Inbox"}), page(wireCount{2, "A & B"})),
	}
}
