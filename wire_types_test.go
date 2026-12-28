package livetemplate

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/livetemplate/livetemplate/internal/send"
	"github.com/livetemplate/livetemplate/internal/session"
	"github.com/livetemplate/livetemplate/internal/upload"
)

// testdata/wire.ts has the TypeScript types of the messages. The client has a copy
// of it (state/wire.ts), and its test compares the two.
//
//	go test -run TestWireTypes .           compares the file with the Go types
//	go test -run TestWireTypes . -update   writes the file

const wireTypesFile = "testdata/wire.ts"

// The tree has no Go type that says its form, see
// docs/specifications/tree-update-specification.md.
const wireTree = `/** A node of the page, or one row of a list. */
export interface TreeNode {
  s?: string[] | number;
  S?: string[][];
  d?: TreeNode[];
  m?: { idKey: string };
  _k?: string;
  /** An array is no node. Without this line, the compiler takes one. */
  length?: never;
  [slot: number]: Slot;
}

export type Slot = string | TreeNode | ListChange[];

/** Remove, update, insert after, append, prepend, order. */
export type ListChange =
  | ["r", string]
  | ["u", string, TreeNode]
  | ["i", string, TreeNode]
  | ["a", TreeNode[], string[]?, { idKey: string }?]
  | ["p", TreeNode[]]
  | ["o", string[]];
`

type pongMessage struct {
	Pong bool `json:"pong"`
}

// A value in one of these is the only one that its field can have.
var (
	serverMessages = []any{
		send.UpdateResponse{},
		topicErrorEnvelope{Type: "error"},
		pongMessage{Pong: true},
		upload.UploadStartResponse{},
		upload.UploadProgressMessage{Type: "upload_progress"},
		upload.CancelUploadResponse{Type: "upload_cancelled"},
	}
	browserMessages = []any{
		send.ActionMessage{},
		upload.UploadStartMessage{Action: "upload_start"},
		upload.UploadChunkMessage{Action: "upload_chunk"},
		upload.UploadCompleteMessage{Action: "upload_complete"},
		upload.UploadCompleteHTTPMessage{Action: "upload_complete"},
		upload.CancelUploadMessage{Action: "cancel_upload"},
	}
)

func TestWireTypes(t *testing.T) {
	if b, err := json.Marshal(pongMessage{Pong: true}); err != nil || string(b) != string(session.PongMessage) {
		t.Errorf("core sends the pong %s, and its type is for %s: %v", session.PongMessage, b, err)
	}
	ts := typeScript{done: map[reflect.Type]bool{}}
	fmt.Fprintf(&ts.text, "// Made from the Go types of livetemplate, do not edit. In livetemplate:\n"+
		"//   go test -run TestWireTypes . -update\n\nexport const WIRE = %d;\n\n%s", send.Wire, wireTree)
	ts.union("ServerMessage", serverMessages)
	ts.fromBrowser = true
	ts.union("BrowserMessage", browserMessages)

	got := ts.text.String()
	if *updateWire {
		if err := os.WriteFile(wireTypesFile, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	if want, err := os.ReadFile(wireTypesFile); err != nil || string(want) != got {
		t.Errorf("%s differs from the Go types (%v). Run go test -run TestWireTypes . -update, "+
			"and copy the file to state/wire.ts of the client\ngot:\n%s", wireTypesFile, err, got)
	}
}

// typeScript writes each struct one time.
type typeScript struct {
	text        strings.Builder
	done        map[reflect.Type]bool
	fromBrowser bool
}

func (ts *typeScript) union(name string, messages []any) {
	var names []string
	for _, m := range messages {
		names = append(names, ts.name(reflect.ValueOf(m)))
	}
	fmt.Fprintf(&ts.text, "\nexport type %s =\n  | %s;\n", name, strings.Join(names, "\n  | "))
}

func (ts *typeScript) name(v reflect.Value) string {
	t := v.Type()
	if t.Kind() == reflect.Struct {
		return ts.object(v)
	}
	if !v.IsZero() {
		b, _ := json.Marshal(v.Interface())
		return string(b)
	}
	elem := func() string { return ts.name(reflect.Zero(t.Elem())) }
	switch t.Kind() {
	case reflect.String:
		return "string"
	case reflect.Bool:
		return "boolean"
	case reflect.Int, reflect.Int64, reflect.Uint64:
		return "number"
	case reflect.Interface:
		return "unknown"
	case reflect.Pointer:
		return elem() + " | null"
	case reflect.Slice:
		return elem() + "[]"
	case reflect.Map:
		return "Record<string, " + elem() + ">"
	}
	panic("no TypeScript for " + t.String())
}

func (ts *typeScript) object(v reflect.Value) string {
	t := v.Type()
	name := strings.ToUpper(t.Name()[:1]) + t.Name()[1:]
	if ts.done[t] {
		return name
	}
	ts.done[t] = true
	text := fmt.Sprintf("\nexport interface %s {\n", name)
	for i := range t.NumField() {
		key, omit := jsonKey(t, t.Field(i))
		if key == "" {
			continue
		}
		kind := ts.name(v.Field(i))
		if key == "tree" {
			kind = "TreeNode"
		}
		switch k := t.Field(i).Type.Kind(); {
		case omit:
			key, kind = key+"?", strings.TrimSuffix(kind, " | null")
		case !ts.fromBrowser && (k == reflect.Map || k == reflect.Slice):
			kind += " | null" // the JSON of a nil map or list
		}
		text += fmt.Sprintf("  %s: %s;\n", key, kind)
	}
	ts.text.WriteString(text + "}\n")
	return name
}

var plainKey = regexp.MustCompile(`^[A-Za-z_]\w*$`)

// jsonKey returns the name of a field in the JSON and if it can be absent, or "" for a
// field that is not in the JSON. It panics for a tag that has no type here, because a
// wrong type only shows in the client.
func jsonKey(t reflect.Type, f reflect.StructField) (key string, omit bool) {
	tag := f.Tag.Get("json")
	if tag == "-" || !f.IsExported() && !f.Anonymous {
		return "", false
	}
	key, option, _ := strings.Cut(tag, ",")
	omit = option == "omitempty" || option == "omitzero"
	if f.Anonymous || !plainKey.MatchString(key) || option != "" && !omit {
		panic(fmt.Sprintf("no TypeScript for the field %s.%s with the tag `json:%q`. Give it a name, "+
			"and no option except omitempty or omitzero", t.Name(), f.Name, tag))
	}
	return key, omit
}

func TestWireTypesOfFields(t *testing.T) {
	type Inner struct{}
	type Good struct {
		A      int `json:"a"`
		B      int `json:"b,omitzero"`
		Only   int `json:"-"`
		hidden int
	}
	type NoTag struct{ A int }
	type NoName struct {
		A int `json:",omitempty"`
	}
	type AsString struct {
		A int `json:"a,string"`
	}
	type Embedded struct {
		Inner `json:"inner"`
	}
	for _, tc := range []struct {
		message any
		want    string
	}{
		{Good{hidden: 1}, "\nexport interface Good {\n  a: number;\n  b?: number;\n}\n"},
		{NoTag{}, "NoTag.A"},
		{NoName{}, "NoName.A"},
		{AsString{}, "AsString.A"},
		{Embedded{}, "Embedded.Inner"},
	} {
		ts := typeScript{done: map[reflect.Type]bool{}}
		got := func() (got string) {
			defer func() {
				if p := recover(); p != nil {
					got = fmt.Sprint(p)
				}
			}()
			ts.object(reflect.ValueOf(tc.message))
			return ts.text.String()
		}()
		if got != tc.want && !strings.HasPrefix(got, "no TypeScript for the field "+tc.want+" ") {
			t.Errorf("%T gives %q, want %q", tc.message, got, tc.want)
		}
	}
}
