package send

import (
	"slices"

	"github.com/livetemplate/livetemplate/internal/build"
	"github.com/livetemplate/livetemplate/internal/jsonutil"
	"github.com/livetemplate/livetemplate/internal/keys"
)

// Difference is the first place where two values are not equal. At is the path of
// a slot, or "Page".
type Difference struct {
	At string
	// Kind is "value", "html" (the static HTML of a part or of the rows), "rows"
	// (the keys, in their order), "key" (the slot of the key) or "form" (what kind of
	// value it is). The caller adds "title", "tags", "message" (nobody can read it) and "op"
	// (an operation that a browser cannot do), whose name is then in Op.
	Kind, Op  string
	Got, Want any // texts, or lists of texts
}

// Same compares two values as they are in a message, and returns nil if they are
// equal.
func Same(got, want any) *Difference { return same(got, want, "") }

func same(got, want any, at string) *Difference {
	not := func(kind string, got, want any) *Difference {
		if at == "" {
			at = "Page"
		}
		return &Difference{At: at, Kind: kind, Got: got, Want: want}
	}
	if g, ok := got.([]any); ok {
		w, ok := want.([]any)
		if !ok {
			return not("form", form(got), form(want))
		}
		return sameOps(g, w, at)
	}
	g, gotNode := fields(got)
	w, wantNode := fields(want)
	if !gotNode || !wantNode {
		g, gotText := got.(string)
		w, wantText := want.(string)
		switch {
		case got == nil && want == nil:
		case !gotText || !wantText:
			return not("form", form(got), form(want))
		case !sameText(g, w):
			return not("value", got, want)
		}
		return nil
	}
	gotRows, gotList := g["d"].([]any)
	wantRows, wantList := w["d"].([]any)
	if gotList != wantList {
		return not("form", form(got), form(want))
	}
	if gotList && len(gotRows) == 0 && len(wantRows) == 0 {
		return nil // Build gives an empty list no static HTML of a row, and no key
	}
	gs, _ := texts(g["s"])
	ws, _ := texts(w["s"])
	if !slices.EqualFunc(gs, ws, sameText) {
		return not("html", gs, ws)
	}
	if gotList {
		gm, wm := idKeyOf(g), idKeyOf(w)
		if gm != wm {
			return not("key", gm, wm)
		}
		gk, wk := make([]string, len(gotRows)), make([]string, len(wantRows))
		for i, r := range gotRows {
			gk[i] = keyOf(g, r)
		}
		for i, r := range wantRows {
			wk[i] = keyOf(w, r)
		}
		if !slices.EqualFunc(gk, wk, sameText) {
			return not("rows", gk, wk)
		}
		for i := range gotRows {
			if equalNodes(gotRows[i], wantRows[i]) {
				continue
			}
			if d := same(gotRows[i], wantRows[i], rowAt(at, gk[i])); d != nil {
				return d
			}
		}
		return nil
	}
	if gk, _ := g["_k"].(string); gk != "" || w["_k"] != nil {
		if wk, _ := w["_k"].(string); !sameText(gk, wk) {
			return not("key", gk, wk)
		}
	}
	for _, i := range slotNumbers(g, w) {
		k := build.PositionKey(i)
		gv, inGot := g[k]
		wv, inWant := w[k]
		if inGot != inWant { // null is not the same as no slot
			at = keys.Slot(at, k)
			return not("form", formAt(gv, inGot), formAt(wv, inWant))
		}
		if d := same(gv, wv, keys.Slot(at, k)); d != nil {
			return d
		}
	}
	return nil
}

// sameText compares two texts as a browser gets them.
func sameText(a, b string) bool { return a == b || keys.InMessage(a) == keys.InMessage(b) }

// sameKey compares the row that two operations name. An operation without the key
// of a row has rows or an order there.
func sameKey(a, b any) bool {
	g, isKey := a.(string)
	w, also := b.(string)
	return isKey == also && sameText(g, w)
}

func idKeyOf(list map[string]any) string { return idKeyIn(list["m"]) }

func idKeyIn(v any) string {
	m, _ := v.(map[string]any)
	k, _ := m["idKey"].(string)
	return k
}

// sameOps compares the operations of a list. A difference in a new row has the path of
// the list, because an operation does not say which slot has the key of the row.
func sameOps(got, want []any, at string) *Difference {
	not := func(kind string, got, want any) *Difference {
		return &Difference{At: at, Kind: kind, Got: got, Want: want}
	}
	if len(got) != len(want) {
		return not("form", summary(got), summary(want))
	}
	for i := range got {
		g, _ := got[i].([]any)
		w, _ := want[i].([]any)
		if len(g) != len(w) || len(g) < 2 || g[0] != w[0] || !sameKey(g[1], w[1]) {
			return not("form", summary(got), summary(want))
		}
		for j := 1; j < len(g); j++ {
			if gt, ok := texts(g[j]); ok {
				wt, ok := texts(w[j])
				if !ok || !slices.EqualFunc(gt, wt, sameText) {
					kind := "rows"
					if j == 2 {
						kind = "html"
					}
					return not(kind, gt, wt)
				}
				continue
			}
			gr, isRows := g[j].([]any)
			wr, _ := w[j].([]any)
			if isRows {
				if len(gr) != len(wr) {
					return not("form", summary(got), summary(want))
				}
				for n := range gr {
					if d := same(gr[n], wr[n], at); d != nil {
						d.At = at
						return d
					}
				}
				continue
			}
			if j == 3 {
				if gk, wk := idKeyIn(g[j]), idKeyIn(w[j]); gk != wk {
					return not("key", gk, wk)
				}
				continue
			}
			key, _ := g[1].(string)
			if d := same(g[j], w[j], rowAt(at, key)); d != nil {
				if g[0] != "u" {
					d.At = at
				}
				return d
			}
		}
	}
	return nil
}

// formAt is form for a slot that can be missing.
func formAt(v any, has bool) string {
	if has && v == nil {
		return "null"
	}
	return form(v)
}

// form names the kind of a value.
func form(v any) string {
	switch v.(type) {
	case nil:
		return "nothing"
	case string:
		return "a text"
	case []any:
		return "changes of a list"
	}
	if m, ok := fields(v); ok {
		if m["d"] != nil {
			return "a list"
		}
		return "a part"
	}
	b, _ := jsonutil.API.Marshal(v)
	return string(b)
}

// summary names operations, with the keys of the rows and no value.
func summary(ops []any) (out []string) {
	for _, o := range ops {
		op, _ := o.([]any)
		if len(op) < 2 {
			continue
		}
		name, _ := op[0].(string)
		if k, ok := op[1].(string); ok {
			name += " " + k
		}
		out = append(out, name)
	}
	return out
}

// equalNodes compares two nodes without a map for each. False says only that same
// must look. It is not the DeepEqual of Diff, because a check with that function
// has its bugs.
func equalNodes(got, want any) bool {
	g, ok := got.(*build.TreeNode)
	w, also := want.(*build.TreeNode)
	if !ok || !also || g.Range != nil || w.Range != nil || g.AutoKey != w.AutoKey ||
		len(g.Dynamics) != len(w.Dynamics) || !slices.Equal(g.Statics, w.Statics) {
		return false
	}
	for i, v := range g.Dynamics {
		s, isText := v.(string)
		t, alsoText := w.Dynamics[i].(string)
		if isText != alsoText || s != t || !isText && !equalNodes(v, w.Dynamics[i]) {
			return false
		}
	}
	return true
}
