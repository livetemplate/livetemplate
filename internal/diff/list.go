package diff

import (
	"slices"
	"sort"
	"strings"
)

// maxInsertPlaces is the number of places with new rows that operations can
// have. With more places, the full list is smaller.
const maxInsertPlaces = 3

// list is a list before and after a change. The server copy has the old rows in
// one of two forms: the full rows (old.Items), or keys and hashes
// (old.StreamState).
type list struct {
	old, new         *RangeData
	oldKeys, newKeys []string
	oldAt, newAt     map[string]int // the place of each key
	added            []string       // the keys that only the new list has, in order
	keySlot          int            // the slot of a row that has its key, or -1
}

func newList(oldList, newRange *RangeData) *list {
	l := &list{old: oldList, new: newRange}
	statics := newRange.Statics
	if len(newRange.Items) == 0 {
		statics = oldList.Statics // an empty list has no HTML of a row
	}
	l.keySlot = keyPosition(statics)
	if s := oldList.StreamState; s != nil {
		l.oldKeys = s.Keys
	} else {
		l.oldKeys = rowKeys(oldList.Items, l.keySlot)
	}
	l.newKeys = rowKeys(newRange.Items, l.keySlot)
	l.oldAt = placeOf(l.oldKeys)
	if slices.Equal(l.oldKeys, l.newKeys) {
		l.newAt = l.oldAt
		return l
	}
	l.newAt = placeOf(l.newKeys)
	for _, k := range l.newKeys {
		if !l.isOld(k) {
			l.added = append(l.added, k)
		}
	}
	return l
}

func rowKeys(items []interface{}, keySlot int) []string {
	out := make([]string, len(items))
	for i, item := range items {
		out[i] = rowKey(item.(*TreeNode), keySlot)
	}
	return out
}

func placeOf(keys []string) map[string]int {
	at := make(map[string]int, len(keys))
	for i, k := range keys {
		at[k] = i
	}
	return at
}

func (l *list) isOld(key string) bool {
	_, ok := l.oldAt[key]
	return ok
}

// compareList gives the operations that turn the old list into the new one, in
// the sequence in which the client does them: remove, update, add, order. ok is
// false when the client needs the full list.
func compareList(oldNode, newNode *TreeNode, rec *Recorder) (ops []interface{}, ok bool) {
	before := rec.mark()
	if rowHTMLChanged(oldNode, newNode) {
		rec.fullList(FullRowHTML, oldNode, newNode, before)
		return nil, false
	}
	l := newList(oldNode.Range, newNode.Range)
	if len(l.oldAt) != len(l.oldKeys) || len(l.newAt) != len(l.newKeys) {
		rec.fullList(FullKeys, oldNode, newNode, before) // a key does not name one row
		return nil, false
	}
	if l.insertPlaces() > maxInsertPlaces {
		rec.fullList(FullPlaces, oldNode, newNode, before)
		return nil, false
	}
	ops = removeRows(l, make([]interface{}, 0, 4), rec)
	ops, full := updateRows(l, ops, rec)
	if full != nil {
		rec.fullList(full, oldNode, newNode, before)
		return nil, false
	}
	ops = addRows(l, newNode.Metadata, ops, rec)
	ops = orderRows(l, ops, rec)
	rec.changes(ListsChanges)
	return ops, true
}

// rowHTMLChanged reports rows from another template, or with their key in
// another slot. An empty list has no HTML of a row, so it fits each template.
func rowHTMLChanged(oldNode, newNode *TreeNode) bool {
	if len(oldNode.Range.Statics) == 0 || len(newNode.Range.Statics) == 0 {
		return false
	}
	return !slices.Equal(oldNode.Range.Statics, newNode.Range.Statics) ||
		oldNode.Metadata != nil && newNode.Metadata != nil && oldNode.Metadata.IDKey != newNode.Metadata.IDKey
}

// insertPlaces counts the places with new rows. Rows that stand together are
// one place.
func (l *list) insertPlaces() int {
	if len(l.added) <= maxInsertPlaces {
		return len(l.added)
	}
	places, afterNew := 0, false
	for _, k := range l.newKeys {
		isNew := !l.isOld(k)
		if isNew && !afterNew {
			places++
		}
		afterNew = isNew
	}
	return places
}

func removeRows(l *list, ops []interface{}, rec *Recorder) []interface{} {
	if len(l.newKeys)-len(l.added) == len(l.oldKeys) {
		rec.rows(RowsGone, l, false)
		return ops
	}
	rec.rows(RowsGone, l, true)
	var gone []string
	for _, k := range l.oldKeys {
		if _, ok := l.newAt[k]; !ok {
			gone = append(gone, k)
		}
	}
	sort.Strings(gone)
	for _, k := range gone {
		ops = append(ops, []interface{}{"r", k})
	}
	return ops
}

// updateRows sends the values that changed in the rows that stay. full is the
// rule that applies when the client needs the full list.
func updateRows(l *list, ops []interface{}, rec *Recorder) (_ []interface{}, full *Rule) {
	before := len(ops)
	if l.old.StreamState != nil {
		var ok bool
		if ops, ok = updateSmallRows(l, ops); !ok {
			return nil, FullKeys
		}
	} else {
		for i, key := range l.newKeys {
			at, stays := l.oldAt[key]
			if !stays {
				continue
			}
			rec.enterRow(key)
			payload, ok := updateFromRow(l.old.Items[at].(*TreeNode), l.new.Items[i].(*TreeNode), rec)
			rec.leave()
			if !ok {
				return nil, FullInRow
			}
			if payload != nil {
				ops = append(ops, []interface{}{"u", key, payload})
			}
		}
	}
	rec.rows(RowsChanged, l, len(ops) > before)
	if len(ops) > before {
		rec.changes(RowValues)
	}
	return ops, nil
}

// updateFromRow returns the values of a row that changed.
func updateFromRow(old, row *TreeNode, rec *Recorder) (payload map[string]interface{}, ok bool) {
	if TreeNodeEqual(old, row) {
		return nil, true
	}
	payload = Compare(old, row, rec).ToMap()
	// A list in the row that must go in full brings the HTML of its rows, which
	// an update carries only when the HTML of the row changed too.
	if holdsHTML(payload) && sameHTML(old, row) {
		return nil, false
	}
	return payload, len(payload) > 0
}

// textKeySlot is the slot of the key when no other slot is in the key
// attribute, and else -1. A row that keeps its key then keeps this slot. With
// two slots, as in data-key="{{.A}}{{.B}}", the values can change and give the
// same key.
func textKeySlot(statics []string, keySlot int) int {
	if keySlot < 0 || keySlot+1 >= len(statics) || !strings.Contains(statics[keySlot+1], `"`) {
		return -1
	}
	return keySlot
}

// addRows puts the new rows at the start, at the end, or after a row.
func addRows(l *list, meta *TreeMetadata, ops []interface{}, rec *Recorder) []interface{} {
	rows, n := l.new.Items, len(l.added)
	rec.rows(RowsNew, l, n > 0)
	switch {
	case n == 0:
		return ops
	case len(l.oldKeys) == 0:
		// The client has not seen a row yet, so it needs the HTML too.
		op := []interface{}{"a", rows, l.new.Statics}
		if meta != nil {
			op = append(op, map[string]interface{}{"idKey": meta.IDKey})
		}
		return append(ops, op)
	case slices.Equal(l.newKeys[:n], l.added):
		return append(ops, []interface{}{"p", rows[:n:n]})
	case slices.Equal(l.newKeys[len(l.newKeys)-n:], l.added):
		return append(ops, []interface{}{"a", rows[len(rows)-n:]})
	}
	for _, key := range l.added {
		if i := l.newAt[key]; i == 0 {
			ops = append(ops, []interface{}{"p", rows[:1:1]})
		} else {
			ops = append(ops, []interface{}{"i", l.newKeys[i-1], rows[i]})
		}
	}
	return ops
}

// orderRows sends the new order when the rows that stay changed places among
// themselves.
func orderRows(l *list, ops []interface{}, rec *Recorder) []interface{} {
	last := -1
	for _, k := range l.newKeys {
		at, stays := l.oldAt[k]
		if stays && at < last {
			rec.rows(RowsOrder, l, true)
			return append(ops, []interface{}{"o", l.newKeys})
		}
		if stays {
			last = at
		}
	}
	rec.rows(RowsOrder, l, false)
	return ops
}
