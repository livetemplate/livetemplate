package send

import (
	"encoding/json"
	"reflect"
	"slices"
	"strconv"

	"github.com/livetemplate/livetemplate/inspect"
	"github.com/livetemplate/livetemplate/internal/jsonutil"
)

// Sizes divides the bytes of a message. Each slot that Diff compared has its
// own part, so a part of the page whose HTML did not change is divided further.
// old is the server copy before the update as JSON, or nil. unchanged counts the
// bytes of values that old has at the same place.
//
// The sizes add up to the length of the message, and the names and brackets
// around the values are "the rest".
func Sizes(msg, old []byte) (sizes []inspect.Size, unchanged int) {
	var fields map[string]json.RawMessage
	var tree, was map[string]any
	if json.Unmarshal(msg, &fields) != nil {
		return []inspect.Size{{Label: "the rest", Bytes: len(msg)}}, 0
	}
	raw, ok := fields["tree"]
	if !ok {
		raw = msg // ExecuteUpdates writes only the tree
	}
	_ = json.Unmarshal(raw, &tree)
	_ = json.Unmarshal(old, &was)
	c := &counter{known: map[int]bool{}}
	c.table, _ = tree["S"].([]any)

	rest := len(msg)
	add := func(at, label string, n int) {
		if n > 0 {
			sizes = append(sizes, inspect.Size{At: at, Label: label, Bytes: n})
			rest -= n
		}
	}
	var slots func(raw json.RawMessage, was map[string]any, at string)
	slots = func(raw json.RawMessage, was map[string]any, at string) {
		var values map[string]json.RawMessage
		_ = json.Unmarshal(raw, &values)
		for _, i := range slotNumbers(values) {
			key, value := strconv.Itoa(i), values[strconv.Itoa(i)]
			var v any
			_ = json.Unmarshal(value, &v)
			part, isPart := v.(map[string]any)
			before, _ := was[key].(map[string]any)
			if isPart && part["s"] == nil && part["d"] == nil {
				slots(value, before, at+key+".")
				continue
			}
			same := min(c.value(was[key], v), len(value))
			unchanged += same
			add(at+key, "changes", len(value)-same)
			add(at+key, "did not change", same)
		}
	}
	slots(raw, was, "")
	for i := range c.known {
		unchanged += size(c.table[i])
	}

	var page map[string]json.RawMessage
	_ = json.Unmarshal(raw, &page)
	add("", "page HTML", len(page["s"]))
	if was != nil && reflect.DeepEqual(was["s"], tree["s"]) {
		unchanged += len(page["s"])
	}
	add("", "table of static HTML", len(page["S"]))
	add("", "title", len(fields["title"]))
	add("", "the reply", len(fields["meta"]))
	add("", "the update number", len(fields["number"]))
	add("", "the rest", rest)
	return sizes, unchanged
}

func slotNumbers(values map[string]json.RawMessage) (slots []int) {
	for k := range values {
		if i, err := strconv.Atoi(k); err == nil {
			slots = append(slots, i)
		}
	}
	slices.Sort(slots)
	return slots
}

// counter counts the bytes of new values that the old values have at the same
// place.
type counter struct {
	table []any        // the static HTML that the message has one time
	known map[int]bool // the parts of table that the browser has
}

// value counts one slot, without its number.
func (c *counter) value(was, now any) int {
	old, _ := was.(map[string]any)
	switch now := now.(type) {
	case map[string]any:
		n := c.fields(old, now, "")
		if n > 0 && n == size(now)-1 { // each field counts with a comma, and the last one has none
			n++
		}
		return n
	case []any:
		return c.rows(old, now, nil)
	}
	if was != nil && reflect.DeepEqual(was, now) {
		return size(now)
	}
	return 0
}

// fields counts the values of a part or a row, each with its name and comma. The
// field key has the key of a row, which never counts.
func (c *counter) fields(old, now map[string]any, key string) (n int) {
	if old == nil {
		return 0
	}
	for k, v := range now {
		index, isIndex := v.(float64)
		_, isPart := v.(map[string]any)
		switch {
		case k == "m", k == "_k", k == key:
		case k == "d":
			list, _ := v.([]any)
			n += c.rows(old, list, now)
		case k == "s" && isIndex && int(index) < len(c.table):
			if reflect.DeepEqual(old[k], c.table[int(index)]) {
				c.known[int(index)] = true
				n += size(k) + 1 + size(v) + 1
			}
		case isPart:
			same := c.value(old[k], v)
			if n += same; same > 0 && same == size(v) {
				n += size(k) + 2
			}
		case old[k] != nil && reflect.DeepEqual(old[k], v):
			n += size(k) + 1 + size(v) + 1
		}
	}
	return n
}

// rows counts the rows of a full list, or the updates of rows, against the old
// rows that have their keys.
func (c *counter) rows(old map[string]any, list []any, now map[string]any) (n int) {
	was, _ := old["d"].([]any)
	rows := make(map[string]map[string]any, len(was))
	for _, r := range was {
		if row, ok := r.(map[string]any); ok {
			rows[rowKey(old, row)] = row
		}
	}
	for _, e := range list {
		switch e := e.(type) {
		case map[string]any:
			n += c.fields(rows[rowKey(now, e)], e, keyField(now))
		case []any:
			if len(e) == 3 && e[0] == "u" {
				key, _ := e[1].(string)
				changes, _ := e[2].(map[string]any)
				n += c.fields(rows[key], changes, keyField(old))
			}
		}
	}
	return n
}

func keyField(list map[string]any) string {
	meta, _ := list["m"].(map[string]any)
	field, _ := meta["idKey"].(string)
	return field
}

// rowKey is the key of a row. Build leaves out a key that is empty.
func rowKey(list, row map[string]any) string {
	key, _ := row[keyField(list)].(string)
	return key
}

func size(v any) int {
	b, err := jsonutil.API.Marshal(v)
	if err != nil {
		return 0
	}
	return len(b)
}
