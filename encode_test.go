package livetemplate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"

	"github.com/gorilla/websocket"

	"github.com/livetemplate/livetemplate/inspect"
	"github.com/livetemplate/livetemplate/internal/build"
	"github.com/livetemplate/livetemplate/internal/jsonutil"
	"github.com/livetemplate/livetemplate/internal/send"
	"github.com/livetemplate/livetemplate/pubsub"
)

// TestEncodeRandom compares the encoder with the old one. The trees have what a
// template seldom gives: nodes with many slots, bytes that are not UTF-8, and the
// same static HTML in different arrays.
func TestEncodeRandom(t *testing.T) {
	t.Parallel()
	texts := []string{"", "a", "<b>&amp;</b>", "\"\\\n\r\t\x00\x1f\x7f\b\f", "\u2028x\u2029", "é\U0001F600", "bad\xff\xc3(", "\ufffd", "plain text"}
	parts := [][]string{{"<p>", "</p>"}, {"<b>\u2028", "</b>"}, {"", ""}, {"<li data-key=\"", "\">", "</li>"}, {""}, {"\xff"}}
	tables, wide := 0, 0
	for seed := range int64(4000) {
		r := rand.New(rand.NewSource(seed))
		text := func() string { return texts[r.Intn(len(texts))] }
		statics := func() []string {
			s := parts[r.Intn(len(parts))]
			if r.Intn(2) == 0 {
				s = slices.Clone(s)
			}
			return s
		}
		var node func(depth int) *treeNode
		node = func(depth int) *treeNode {
			n := &treeNode{}
			if r.Intn(2) == 0 {
				n.Statics = statics()
			}
			if r.Intn(6) == 0 {
				n.AutoKey = text()
			}
			slots := r.Intn(4)
			if r.Intn(60) == 0 {
				slots = r.Intn(130)
				wide++
			}
			for i := range slots {
				switch k := r.Intn(8); {
				case k == 0:
				case k < 4 || depth == 0:
					n.SetDynamic(i, text())
				case k == 4:
					n.SetDynamic(i, []any{
						[]any{"r", text()},
						[]any{"u", text(), &build.TreeNode{Statics: statics(), Dynamics: []any{text(), nil, "x", nil, nil, nil, nil, nil, nil, nil, nil, nil, node(depth - 1)}, Metadata: &build.TreeMetadata{IDKey: "_k"}}},
						[]any{"a", []any{node(0), node(0)}, statics(), map[string]any{"idKey": "0"}},
						[]any{"o", []string{text(), text()}},
					})
				default:
					n.SetDynamic(i, node(depth-1))
				}
			}
			if r.Intn(5) == 0 && depth > 0 {
				n.Range = &build.RangeData{Statics: statics()}
				if r.Intn(4) > 0 {
					n.Range.Items = []any{}
				}
				for range r.Intn(4) {
					n.Range.Items = append(n.Range.Items, node(depth-1))
				}
				n.Metadata = build.NewTreeMetadata("_k")
			}
			return n
		}
		c := changes{tree: node(3)}
		if r.Intn(2) == 0 {
			title := text()
			c.Title = &title
		}
		if r.Intn(2) == 0 {
			value := text()
			c.Tags = send.Tags{"html": {"lang": &value, text(): nil}, "body": {}}
		}
		page := Must(New("page", WithParseText("x"))).NewPage()
		for _, reply := range []*ResponseMetadata{
			nil, {Success: true, Errors: map[string]string{}, Action: text()},
			{Errors: map[string]string{"b": text(), "a": "<", "c\n": "x"}, Capabilities: []string{"x", text()}, Attributes: []string{"lvt-on:click"}},
		} {
			answers, number := uint64(r.Intn(3)), uint64(r.Intn(3))
			cause := send.Cause{Reply: reply, Answers: answers, Reset: [][]string{nil, {}, {text(), "<"}}[r.Intn(3)]}
			if r.Intn(3) == 0 {
				cause.Push = &[]send.PushedEvent{{To: text(), Event: "a"}, {To: "b", Event: text(), Data: json.RawMessage(`{"n":[1,"\u003c"]}`)}}
			}
			got, err := page.encode(c, cause, numbered(number))
			want, wantErr := oldEncode(c, cause, number)
			if err != nil || wantErr != nil || !sameMessage(got, want) {
				t.Fatalf("seed %d: errors %v, %v\ngot  %s\nwant %s", seed, err, wantErr, got, want)
			}
			if bytes.Contains(got, []byte(`"S":[`)) {
				tables++
			}
		}
		// The key of a row without a key attribute is a hash of these bytes.
		got, err := c.tree.MarshalJSON()
		want, wantErr := jsonutil.API.Marshal(oldValue(c.tree))
		if err != nil || wantErr != nil || !bytes.Equal(got, want) {
			t.Fatalf("seed %d: errors %v, %v\ngot  %s\nwant %s", seed, err, wantErr, got, want)
		}
	}
	if tables == 0 || wide == 0 {
		t.Errorf("%d messages have a table, and %d nodes have many slots", tables, wide)
	}
}

// numbered is the trace of a message with this number.
func numbered(number uint64) *updateTrace {
	return &updateTrace{transport: "websocket", r: inspect.Record{ID: number, Stages: map[string]inspect.Stage{}}}
}

// TestOneMessage: after the first message, Page.Update and a push of the live
// handler write the same bytes for one state.
func TestOneMessage(t *testing.T) {
	srv, _, handler := setupTopicServerH(t, stepController{}, AsState(&stepState{}), stepPage, WithAuthenticator(headerGroupAuth{}))
	h := handler.(*liveHandler)
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), map[string][]string{"X-Group": {"push"}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ws.Close() }()
	if _, _, err := ws.ReadMessage(); err != nil {
		t.Fatal(err)
	}
	want := messages(t, h.config.Template.NewPage(), steps, nil)
	for i := 1; i < len(steps); i++ {
		if err := h.handleGroupActionMessage(&pubsub.GroupActionMessage{GroupID: "push", Action: "show", Data: map[string]any{"step": i}}); err != nil {
			t.Fatal(err)
		}
		_, got, err := ws.ReadMessage()
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != want[i] {
			t.Errorf("message %d:\nthe push    %s\nPage.Update %s", i, got, want[i])
		}
	}
}

// TestEncodeAllocs: the encoder makes no maps and no copies of the rows.
func TestEncodeAllocs(t *testing.T) {
	if raceEnabled {
		t.Skip("with -race, sync.Pool drops some of the buffers")
	}
	_, c := changesOf(t, listState{"One", encodeRows(1000)})
	n := testing.AllocsPerRun(50, func() {
		if _, _, err := send.Encode(c.tree, send.Cause{}, c.Outside, 0); err != nil {
			t.Fatal(err)
		}
	})
	if n > 5 {
		t.Errorf("the first page of 1,000 rows has %v allocations, want at most 5", n)
	}
}

type encodeRow struct {
	ID   int
	Name string
	Done bool
}

func encodeRows(n int) []encodeRow {
	rows := make([]encodeRow, n)
	for i := range rows {
		rows[i] = encodeRow{i, fmt.Sprintf("Row & <%d>", i), i%3 == 0}
	}
	return rows
}

const encodePage = `<h1>{{.Title}}</h1><ul>{{range .Rows}}<li data-key="{{.ID}}">{{.Name}}{{if .Done}} <b>done</b>{{else}} <i>open</i>{{end}}</li>{{end}}</ul>`

type listState struct {
	Title string
	Rows  []encodeRow
}

// changesOf returns the changes of the last of some states, and their page.
func changesOf(t testing.TB, states ...listState) (*Page, changes) {
	t.Helper()
	tmpl, err := New("page", WithParseText(encodePage))
	if err != nil {
		t.Fatal(err)
	}
	page := tmpl.NewPage()
	var c changes
	for _, state := range states {
		built, err := page.build(tmpl.data(state, nil, nil, false), nil)
		if err != nil {
			t.Fatal(err)
		}
		c = page.diff(built, nil)
		page.retain(built, c, nil)
	}
	return page, c
}

func BenchmarkEncode(b *testing.B) {
	first := listState{"One", encodeRows(1000)}
	changed := listState{"One", encodeRows(1000)}
	changed.Rows[500].Name = "Other"
	for _, bm := range []struct {
		name   string
		states []listState
	}{
		{"FirstPage1000Rows", []listState{first}},
		{"OneRow", []listState{first, changed}},
		{"OneText", []listState{first, {"Two", first.Rows}}},
	} {
		b.Run(bm.name, func(b *testing.B) {
			page, c := changesOf(b, bm.states...)
			reply := &ResponseMetadata{Success: true}
			b.ReportAllocs()
			for b.Loop() {
				if _, err := page.encode(c, send.Cause{Reply: reply}, nil); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
