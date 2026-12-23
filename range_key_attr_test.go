package livetemplate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// TestRange_FixedAttributeIsNotAKey: an attribute with a fixed value doesn't key
// a range's items. The first dynamic here is a list that empties and fills, so
// keying by it sent a "remove" for an item the client didn't have, and the old
// item stayed on the page.
func TestRange_FixedAttributeIsNotAKey(t *testing.T) {
	const body = `{{range $.Dishes}}<p data-key="{{.id}}">{{.name}}</p>{{else}}<p>none</p>{{end}}</div><b>{{$.Err}}</b>{{end}}</div>`
	dish := func(id string) map[string]any { return map[string]any{"id": id, "name": "dish " + id} }
	page := func(err string, dishes ...map[string]any) map[string]any {
		return map[string]any{"Err": err, "Team": []string{"one"}, "Dishes": dishes}
	}
	for _, attr := range []string{`data-testid="list"`, `id="list"`, `data-testid="t" class="list"`} {
		t.Run(attr, func(t *testing.T) {
			tmpl, err := New("fixed-attr")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := tmpl.Parse(`<div>{{range .Team}}<div ` + attr + `>` + body); err != nil {
				t.Fatal(err)
			}
			live := tmpl.NewPage()
			// held is the key each item has in the client's copy of the range,
			// read the way the client reads it.
			var held []string
			for step, state := range []map[string]any{
				page(""), page("bad"), page("", dish("1")), page("", dish("1"), dish("2")), page("", dish("2")), page(""),
			} {
				var out bytes.Buffer
				if err := live.Update(&out, state); err != nil {
					t.Fatal(err)
				}
				var tree map[string]any
				if err := json.Unmarshal(out.Bytes(), &tree); err != nil {
					t.Fatal(err)
				}
				held = applyToHeldKeys(t, held, tree["0"])
				if len(held) != 1 {
					t.Fatalf("step %d: the client holds items %v, want one\n%s", step, held, out.String())
				}
			}
		})
	}
}

// TestRange_PartlyFixedKey: the key in id="row-{{.ID}}" is the whole value, for
// the server and the client alike.
func TestRange_PartlyFixedKey(t *testing.T) {
	tmpl, err := New("partly-fixed-key")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tmpl.Parse(`<ul>{{range .Rows}}<li id="row-{{.ID}}">{{.Name}}</li>{{end}}</ul>`); err != nil {
		t.Fatal(err)
	}
	row := func(id, name string) map[string]string { return map[string]string{"ID": id, "Name": name} }
	page := tmpl.NewPage()
	var held []string
	for _, step := range []struct {
		rows []map[string]string
		want []string
	}{
		{[]map[string]string{row("1", "one")}, []string{"row-1"}},
		{[]map[string]string{row("1", "one"), row("2", "two")}, []string{"row-1", "row-2"}},
		{[]map[string]string{row("1", "one"), row("2", "new")}, []string{"row-1", "row-2"}},
		{[]map[string]string{row("2", "new")}, []string{"row-2"}},
	} {
		var out bytes.Buffer
		if err := page.Update(&out, map[string]any{"Rows": step.rows}); err != nil {
			t.Fatal(err)
		}
		var tree map[string]any
		if err := json.Unmarshal(out.Bytes(), &tree); err != nil {
			t.Fatal(err)
		}
		held = applyToHeldKeys(t, held, tree["0"])
		if !slices.Equal(held, step.want) {
			t.Fatalf("the client holds %v, want %v\n%s", held, step.want, out.String())
		}
	}
}

// TestRange_SharedInnerIDIsNotAKey: when two rows hold the same id inside an
// {{if}}, that id is not their key. A change to one then sends only that row.
func TestRange_SharedInnerIDIsNotAKey(t *testing.T) {
	tmpl, err := New("shared-inner-id")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tmpl.Parse(`<ul>{{range .Posts}}<li data-testid="row"><b>{{.Title}}</b>{{if .Author}}<a data-user-id="{{.Author}}">by</a>{{end}}</li>{{end}}</ul>`); err != nil {
		t.Fatal(err)
	}
	post := func(title string) map[string]any { return map[string]any{"Title": title, "Author": "anna"} }
	page := tmpl.NewPage()
	var out bytes.Buffer
	for _, posts := range [][]map[string]any{{post("one"), post("two")}, {post("one"), post("three")}} {
		out.Reset()
		if err := page.Update(&out, map[string]any{"Posts": posts}); err != nil {
			t.Fatal(err)
		}
	}
	if got := out.String(); strings.Contains(got, `"one"`) || !strings.Contains(got, `"three"`) {
		t.Errorf("changing the second post sent %s, want only that post", got)
	}
}

// applyToHeldKeys follows one update of a range: a whole range, or
// "r", "p", "a" and "u" ops.
func applyToHeldKeys(t *testing.T, held []string, update any) []string {
	t.Helper()
	keysOf := func(items any, idKey string) (out []string) {
		for _, it := range items.([]any) {
			item := it.(map[string]any)
			key, ok := item["_k"]
			if !ok {
				key = item[idKey]
			}
			out = append(out, fmt.Sprint(key))
		}
		return out
	}
	ops, isOps := update.([]any)
	if !isOps {
		if update == nil {
			return held
		}
		r := update.(map[string]any)
		return keysOf(r["d"], r["m"].(map[string]any)["idKey"].(string))
	}
	for _, o := range ops {
		op := o.([]any)
		switch op[0] {
		case "p", "a":
			held = append(held, keysOf(op[1], "0")...)
		case "r", "u":
			at := -1
			for i, k := range held {
				if k == op[1] {
					at = i
				}
			}
			if at < 0 {
				t.Fatalf("op %v names an item the client doesn't hold; it holds %v", op[:2], held)
			}
			if op[0] == "r" {
				held = append(held[:at:at], held[at+1:]...)
			}
		default:
			t.Fatalf("unexpected op %v", op)
		}
	}
	return held
}
