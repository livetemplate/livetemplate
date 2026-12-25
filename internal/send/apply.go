package send

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/livetemplate/livetemplate/internal/build"
	"github.com/livetemplate/livetemplate/internal/keys"
)

// This file reads a message as a browser does, so that a check can compare the
// result with the new tree. It uses no code of Diff, because a check with the same
// code has the same bugs.
//
// A value is a text, a node, or the operations of a list. A node is a
// *build.TreeNode, or the map that JSON gives for it.

// Decode reads a message again: the tree with its static HTML back in each place,
// and what changes outside the live part.
func Decode(message []byte) (tree map[string]any, outside Outside, err error) {
	var m struct {
		Tree map[string]any
		Outside
	}
	if err := json.Unmarshal(message, &m); err != nil {
		return nil, Outside{}, err
	}
	table, _ := m.Tree["S"].([]any)
	delete(m.Tree, "S")
	return m.Tree, m.Outside, putStatics(m.Tree, table)
}

func putStatics(v any, table []any) error {
	switch v := v.(type) {
	case []any:
		for _, e := range v {
			if err := putStatics(e, table); err != nil {
				return err
			}
		}
	case map[string]any:
		for k, e := range v {
			if n, ok := e.(float64); ok && k == "s" {
				if n != float64(int(n)) || n < 0 || int(n) >= len(table) {
					return fmt.Errorf("the message has no static HTML with the number %v", n)
				}
				v[k] = table[int(n)]
			} else if err := putStatics(e, table); err != nil {
				return err
			}
		}
	}
	return nil
}

// Misfit is a change that a browser cannot do. At is the path of its slot.
// Op is the name of the operation, or empty.
//
// Rows are the keys of the rows at that moment, and Want the ones that the operation
// needs, for an operation that names all rows.
type Misfit struct {
	At, Op, Problem string
	Rows, Want      []string
}

func (m *Misfit) Error() string { return "at " + m.At + ": " + m.Problem }

func misfit(at, problem string, args ...any) error {
	if at == "" {
		at = "Page"
	}
	return &Misfit{At: at, Problem: fmt.Sprintf(problem, args...)}
}

// Apply gives the tree that a browser has after a change. It does not change old,
// which is nil before the first message.
func Apply(old, change any) (any, error) { return apply(old, change, "") }

// fields is one level of a node, as in a message. ok is false for another value.
func fields(v any) (m map[string]any, ok bool) {
	switch v := v.(type) {
	case map[string]any:
		return v, true
	case *build.TreeNode:
		if v == nil {
			return nil, false
		}
		m = make(map[string]any, len(v.Dynamics)+3)
		if v.Statics != nil {
			m["s"] = v.Statics
		}
		for i, d := range v.Dynamics {
			if d != nil {
				m[build.PositionKey(i)] = d
			}
		}
		if v.AutoKey != "" {
			m["_k"] = v.AutoKey
		}
		if v.Range != nil {
			m["d"] = v.Range.Items
			if v.Range.Statics != nil {
				m["s"] = v.Range.Statics
			}
		}
		if v.Metadata != nil {
			m["m"] = map[string]any{"idKey": v.Metadata.IDKey}
		}
		return m, true
	}
	return nil, false
}

func apply(old, change any, at string) (any, error) {
	if ops, ok := change.([]any); ok {
		return applyOps(old, ops, at)
	}
	part, ok := fields(change)
	if !ok || part["s"] != nil || part["d"] != nil {
		return change, inFull(change, at) // a text, or a part with its HTML
	}
	was, ok := fields(old)
	if !ok || was["d"] != nil {
		return nil, misfit(at, "the message changes a part that the browser does not have")
	}
	next := maps.Clone(was)
	for k, v := range part {
		if _, has := was[k]; !has {
			return nil, misfit(at, "the message changes the slot %s, which the browser does not have", k)
		}
		value, err := apply(was[k], v, keys.Slot(at, k))
		if err != nil {
			return nil, err
		}
		next[k] = value
	}
	return next, nil
}

// inFull gives an error when a part that comes in full has changes of a list: there
// is no list that they change.
func inFull(v any, at string) error {
	m, ok := v.(map[string]any)
	if !ok {
		if _, ok := v.([]any); ok {
			return misfit(at, "the message has changes of a list in a part that comes in full")
		}
		return nil
	}
	for k, v := range m {
		switch k {
		case "s", "m":
		case "d":
			rows, _ := v.([]any)
			for _, r := range rows {
				if err := inFull(r, at); err != nil {
					return err
				}
			}
		default:
			if err := inFull(v, at); err != nil {
				return err
			}
		}
	}
	return nil
}

func rowAt(at, key string) string { return at + keys.Step(key) }

// keyOf gives the key of a row as a browser reads it.
func keyOf(list map[string]any, row any) string {
	idKey := idKeyOf(list)
	if n, ok := row.(*build.TreeNode); ok {
		return keys.InMessage(n.RowKey(idKey))
	}
	r, _ := fields(row)
	k, ok := r["_k"].(string)
	if !ok {
		k, _ = r[idKey].(string)
	}
	return keys.InMessage(k)
}

// removed takes the place of a row in applyOps.
type removed struct{}

func applyOps(old any, ops []any, at string) (any, error) {
	was, ok := fields(old)
	rows, isList := was["d"].([]any)
	if !ok || !isList {
		return nil, misfit(at, "the message changes a list that the browser does not have")
	}
	next := maps.Clone(was)
	names := make([]string, len(rows))
	for i, r := range rows {
		names[i] = keyOf(next, r)
	}
	rows = slices.Clone(rows)
	// places has the first row of each key. A removed row stays as a gap until closeGaps,
	// so that many operations on a long list do not move its rows each time.
	var places map[string]int
	twice := false
	closeGaps := func() {
		n := 0
		for i, r := range rows {
			if r != any(removed{}) {
				rows[n], names[n] = r, names[i]
				n++
			}
		}
		rows, names, places = rows[:n], names[:n], nil
	}
	place := func(op string, key any) (int, error) {
		if places == nil {
			places, twice = make(map[string]int, len(names)), false
			for i, k := range names {
				if rows[i] == any(removed{}) {
					continue
				}
				if _, has := places[k]; has {
					twice = true
				} else {
					places[k] = i
				}
			}
		}
		k, _ := key.(string)
		i, ok := places[keys.InMessage(k)]
		if !ok {
			return 0, misfit(at, "the operation %q names the row %q, which the browser does not have", op, k)
		}
		return i, nil
	}
	put := func(i int, added ...any) {
		ks := make([]string, len(added))
		for j, r := range added {
			ks[j] = keyOf(next, r)
		}
		rows, names, places = slices.Insert(rows, i, added...), slices.Insert(names, i, ks...), nil
	}
	for _, o := range ops {
		op, _ := o.([]any)
		if len(op) < 2 {
			return nil, misfit(at, "the message has an operation without a value")
		}
		name, _ := op[0].(string)
		switch name {
		case "r", "u", "i":
			i, err := place(name, op[1])
			if err != nil {
				return nil, opError(name, err)
			}
			switch {
			case name == "r":
				rows[i] = removed{}
				if delete(places, names[i]); twice {
					closeGaps()
				}
			case len(op) < 3:
				return nil, opError(name, misfit(at, "the operation %q has no row", name))
			case name == "i":
				if err := inFull(op[2], at); err != nil {
					return nil, opError(name, err)
				}
				put(i+1, op[2])
			default:
				row, err := apply(rows[i], op[2], rowAt(at, names[i]))
				if err != nil {
					return nil, opError(name, err)
				}
				rows[i] = row
			}
		case "a", "p":
			added, ok := op[1].([]any)
			if !ok {
				return nil, opError(name, misfit(at, "the operation %q has no rows", name))
			}
			for _, r := range added {
				if err := inFull(r, at); err != nil {
					return nil, opError(name, err)
				}
			}
			if len(op) > 2 {
				next["s"] = op[2]
			}
			if len(op) > 3 {
				next["m"] = op[3]
			}
			if name == "a" {
				put(len(rows), added...)
			} else {
				put(0, added...)
			}
		case "o":
			closeGaps()
			order, ok := texts(op[1])
			if !ok || len(order) != len(rows) {
				return nil, &Misfit{At: at, Op: name, Problem: fmt.Sprintf("the new order has %d rows, and the list has %d", len(order), len(rows)), Rows: names, Want: order}
			}
			ordered := make([]any, len(rows))
			atKey := make(map[string]int, len(names))
			for i, k := range names {
				atKey[k] = i
			}
			was := names
			names = make([]string, len(order))
			for i, k := range order {
				k = keys.InMessage(k)
				j, ok := atKey[k]
				if !ok {
					return nil, &Misfit{At: at, Op: name, Problem: fmt.Sprintf("the new order has the row %q, which the browser does not have", k), Rows: was, Want: order}
				}
				delete(atKey, k)
				ordered[i], names[i] = rows[j], k
			}
			rows, places = ordered, nil
		default:
			return nil, opError(name, misfit(at, "there is no operation %q", name))
		}
	}
	closeGaps()
	next["d"] = rows
	return next, nil
}

func opError(name string, err error) error {
	if m, ok := err.(*Misfit); ok && m.Op == "" {
		m.Op = name
	}
	return err
}

// texts reads a list of texts, such as the static HTML of a part.
func texts(v any) ([]string, bool) {
	switch v := v.(type) {
	case []string:
		return v, true
	case []any:
		out := make([]string, len(v))
		for i, e := range v {
			s, ok := e.(string)
			if !ok {
				return nil, false
			}
			out[i] = s
		}
		return out, true
	}
	return nil, false
}

// Rows gives the keys of the list at a path, such as 2["3"].1, or nil.
func Rows(tree any, at string) (keys []string) {
	v := tree
	for at != "" {
		m, ok := fields(v)
		if !ok {
			return nil
		}
		if at[0] == '[' {
			rows, _ := m["d"].([]any)
			i := slices.IndexFunc(rows, func(r any) bool { return strings.HasPrefix(at, rowAt("", keyOf(m, r))) })
			if i < 0 {
				return nil
			}
			at = strings.TrimPrefix(strings.TrimPrefix(at, rowAt("", keyOf(m, rows[i]))), ".")
			v = rows[i]
			continue
		}
		slot := at
		if n := strings.IndexAny(at, ".["); n >= 0 {
			slot = at[:n]
		}
		at = strings.TrimPrefix(at[len(slot):], ".")
		v = m[slot]
	}
	m, _ := fields(v)
	rows, _ := m["d"].([]any)
	for _, r := range rows {
		keys = append(keys, keyOf(m, r))
	}
	return keys
}
