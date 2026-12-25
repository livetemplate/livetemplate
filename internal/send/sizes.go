package send

import (
	"encoding/json"
	"reflect"
	"slices"
	"strconv"

	"github.com/livetemplate/livetemplate/inspect"
	"github.com/livetemplate/livetemplate/internal/jsonutil"
	"github.com/livetemplate/livetemplate/internal/keys"
)

// Sizes divides the bytes of a message. Each slot that Diff compared has its
// own part, so a part of the page whose HTML did not change is divided further.
// old is the server copy before the update as JSON, or nil. unchanged counts the
// bytes of values that old has at the same place, and same has these bytes by the
// path of their value.
//
// The sizes add up to the length of the message, and the names and brackets
// around the values are "the rest".
func Sizes(msg, old []byte) (sizes []inspect.Size, unchanged int, same map[string]int) {
	var fields map[string]json.RawMessage
	var tree, was map[string]any
	if json.Unmarshal(msg, &fields) != nil {
		return []inspect.Size{{Label: "the rest", Bytes: len(msg)}}, 0, nil
	}
	raw := fields["tree"]
	_ = json.Unmarshal(raw, &tree)
	_ = json.Unmarshal(old, &was)
	c := &counter{known: map[int]string{}, at: map[string]int{}}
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
			at := keys.Slot(at, key)
			var v any
			_ = json.Unmarshal(value, &v)
			part, isPart := v.(map[string]any)
			before, _ := was[key].(map[string]any)
			if isPart && part["s"] == nil && part["d"] == nil {
				slots(value, before, at)
				continue
			}
			n := min(c.value(at, was[key], v), len(value))
			unchanged += n
			add(at, "changes", len(value)-n)
			add(at, "did not change", n)
		}
	}
	slots(raw, was, "")
	for i, at := range c.known {
		unchanged += size(c.table[i])
		c.at[at] += size(c.table[i])
	}

	var page map[string]json.RawMessage
	_ = json.Unmarshal(raw, &page)
	add("", "page HTML", len(page["s"]))
	if was != nil && reflect.DeepEqual(was["s"], tree["s"]) {
		unchanged += len(page["s"])
	}
	add("", "table of static HTML", len(page["S"]))
	add("", "title", len(fields["title"]))
	add("", "attributes of <html> and <body>", len(fields["tags"]))
	add("", "the reply", len(fields["meta"]))
	add("", "the update number", len(fields["number"]))
	add("", "the rest", rest)
	return sizes, unchanged, c.at
}

// slotNumbers gives the numbers of the slots that the nodes have, sorted.
func slotNumbers[V any](nodes ...map[string]V) (slots []int) {
	for _, node := range nodes {
		for k := range node {
			if i, err := strconv.Atoi(k); err == nil {
				slots = append(slots, i)
			}
		}
	}
	slices.Sort(slots)
	return slices.Compact(slots)
}

// counter counts the bytes of new values that the old values have at the same
// place.
type counter struct {
	table []any          // the static HTML that the message has one time
	known map[int]string // the parts of table that the browser has, with a place
	at    map[string]int // the bytes of each value, by its path
}

// value counts one slot, without its number.
func (c *counter) value(at string, was, now any) int {
	old, _ := was.(map[string]any)
	switch now := now.(type) {
	case map[string]any:
		n := c.fields(at, old, now, "")
		if n > 0 && n == size(now)-1 { // each field counts with a comma, and the last one has none
			n++
		}
		return n
	case []any:
		return c.rows(at, old, now, nil)
	}
	if was != nil && reflect.DeepEqual(was, now) {
		c.at[at] += size(now)
		return size(now)
	}
	return 0
}

// fields counts the values of a part or a row, each with its name and comma. The
// field key has the key of a row, which never counts.
func (c *counter) fields(at string, old, now map[string]any, key string) (n int) {
	if old == nil {
		return 0
	}
	for k, v := range now {
		index, isIndex := v.(float64)
		_, isPart := v.(map[string]any)
		_, isOps := v.([]any)
		switch {
		case k == "m", k == "_k", k == key:
		case k == "d":
			list, _ := v.([]any)
			n += c.rows(at, old, list, now)
		case k == "s" && isIndex && int(index) < len(c.table):
			if reflect.DeepEqual(old[k], c.table[int(index)]) {
				c.known[int(index)] = at
				n += size(k) + 1 + size(v) + 1
			}
		case isPart, isOps && k != "s":
			same := c.value(keys.Slot(at, k), old[k], v)
			if n += same; same > 0 && same == size(v) {
				n += size(k) + 2
			}
		case old[k] != nil && reflect.DeepEqual(old[k], v):
			n += size(k) + 1 + size(v) + 1
			if k == "s" {
				c.at[at] += size(v)
			} else {
				c.at[keys.Slot(at, k)] += size(v)
			}
		}
	}
	return n
}

// rows counts the rows of a full list, or the updates of rows, against the old
// rows that have their keys.
func (c *counter) rows(at string, old map[string]any, list []any, now map[string]any) (n int) {
	was, _ := old["d"].([]any)
	rows := make(map[string]map[string]any, len(was))
	for _, r := range was {
		if row, ok := r.(map[string]any); ok {
			rows[keyOf(old, row)] = row
		}
	}
	for _, e := range list {
		switch e := e.(type) {
		case map[string]any:
			key := keyOf(now, e)
			n += c.fields(rowAt(at, key), rows[key], e, idKeyOf(now))
		case []any:
			if len(e) == 3 && e[0] == "u" {
				key, _ := e[1].(string)
				changes, _ := e[2].(map[string]any)
				n += c.fields(rowAt(at, key), rows[key], changes, idKeyOf(old))
			}
		}
	}
	return n
}

func size(v any) int {
	b, err := jsonutil.API.Marshal(v)
	if err != nil {
		return 0
	}
	return len(b)
}
