package livetemplate

import (
	"bytes"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/livetemplate/livetemplate/internal/jsonutil"
	"github.com/livetemplate/livetemplate/internal/send"
)

// The encoder of core v0.39 shares no code with the new one, so the tests can
// compare the two. It turns the tree into maps, writes and reads them as JSON,
// moves repeated static HTML into the table, and writes the message.
func oldEncode(c changes, cause send.Cause, number uint64) ([]byte, error) {
	tree, err := jsonutil.API.Marshal(oldValue(c.tree))
	if err != nil {
		return nil, err
	}
	var values map[string]any
	if err := jsonutil.API.Unmarshal(tree, &values); err != nil {
		return nil, err
	}
	moveToTable(values)
	message := UpdateResponse{Tree: values, Title: c.Title, Tags: c.Tags, Meta: cause.Reply, Answers: cause.Answers, Reset: cause.Reset, Uploads: cause.Uploads, Order: cause.Order, Address: cause.Address, Number: number}
	if cause.Push != nil {
		message.Push = *cause.Push
	}
	if len(c.tree.Statics) > 0 {
		message.Wire = send.Wire
	}
	return jsonutil.API.Marshal(message)
}

func oldValue(v any) any {
	switch v := v.(type) {
	case *treeNode:
		if v == nil {
			return nil
		}
		m := map[string]any{}
		if len(v.Statics) > 0 {
			m["s"] = v.Statics
		}
		for i, slot := range v.Dynamics {
			if slot != nil {
				m[strconv.Itoa(i)] = oldValue(slot)
			}
		}
		if v.AutoKey != "" {
			m["_k"] = v.AutoKey
		}
		if v.Range != nil {
			if !v.Range.IsStreamMode() {
				m["d"] = oldValue(v.Range.Items)
			}
			if len(v.Range.Statics) > 0 {
				m["s"] = v.Range.Statics
			}
		}
		if v.Metadata != nil {
			m["m"] = map[string]any{"idKey": v.Metadata.IDKey}
		}
		return m
	case []any:
		if v == nil {
			return nil
		}
		items := make([]any, len(v))
		for i := range v {
			items[i] = oldValue(v[i])
		}
		return items
	case map[string]any:
		m := map[string]any{}
		for name := range v {
			m[name] = oldValue(v[name])
		}
		return m
	}
	return v
}

// moveToTable moves static HTML that occurs more than once in a decoded tree into
// the table S, and reports whether the tree has static HTML.
func moveToTable(tree map[string]any) (hasStatics bool) {
	nodes := map[string][]map[string]any{} // by the static HTML as JSON
	parts := map[string][]string{}
	var walk func(v any)
	walk = func(v any) {
		switch v := v.(type) {
		case map[string]any:
			for name, value := range v {
				list, ok := value.([]any)
				if name != "s" || !ok {
					walk(value)
					continue
				}
				id, texts := fmt.Sprintf("%q", list), []string{}
				for _, part := range list {
					texts = append(texts, part.(string))
				}
				nodes[id], parts[id] = append(nodes[id], v), texts
				hasStatics = hasStatics || len(list) > 0
			}
		case []any:
			for _, item := range v {
				walk(item)
			}
		}
	}
	walk(tree)
	var table []string
	for id := range nodes {
		if len(nodes[id]) > 1 {
			table = append(table, id)
		}
	}
	if len(table) == 0 {
		return hasStatics
	}
	slices.SortFunc(table, func(a, b string) int { return slices.Compare(parts[a], parts[b]) })
	s := make([][]string, len(table))
	for i, id := range table {
		s[i] = parts[id]
		for _, n := range nodes[id] {
			n["s"] = i
		}
	}
	tree["S"] = s
	return hasStatics
}

// sameMessage compares two messages. For a byte that is not UTF-8, one encoder
// writes \ufffd and the other the character itself.
func sameMessage(a, b []byte) bool {
	one := func(m []byte) string { return strings.ReplaceAll(string(m), `\ufffd`, "\ufffd") }
	return bytes.Equal(a, b) || one(a) == one(b)
}

var encodeChecked atomic.Int64

// With LVT_ORACLE=1, the old encoder also writes each message of each test.
// TestMain calls compareEncoders before the tests, and what it returns after them.
func compareEncoders() (end func()) {
	if os.Getenv("LVT_ORACLE") == "" {
		return func() {}
	}
	encodeCheck = func(c changes, cause send.Cause, number uint64, got []byte) {
		want, err := oldEncode(c, cause, number)
		if err != nil || !sameMessage(got, want) {
			panic(fmt.Sprintf("the encoders differ (%v)\ngot  %s\nwant %s", err, got, want))
		}
		encodeChecked.Add(1)
	}
	return func() { fmt.Println("messages compared with the old encoder:", encodeChecked.Load()) }
}
