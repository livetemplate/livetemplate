package build

import (
	"slices"
	"sync"

	jsoniter "github.com/json-iterator/go"

	"github.com/livetemplate/livetemplate/internal/jsonutil"
)

// MarshalJSON writes the node with the keys of a message: a slot has its number,
// "_k" is the key of a row, "d" has the rows, "m" the metadata and "s" the
// static HTML.
func (tn *TreeNode) MarshalJSON() ([]byte, error) { return tn.AppendJSON(nil) }

// AppendJSON appends the text of MarshalJSON to buf.
func (tn *TreeNode) AppendJSON(buf []byte) ([]byte, error) {
	s := jsonutil.API.BorrowStream(nil)
	defer jsonutil.API.ReturnStream(s)
	treeWriter{Stream: s}.node(tn, nil)
	return append(buf, s.Buffer()...), s.Error
}

// Statics counts the static HTML of a message.
type Statics struct {
	Parts int // the places with static HTML
	Table int // the texts in the table "S", which are in more than one place
}

// WriteTree writes the tree of a message, and counts its static HTML. Static HTML
// that occurs more than once goes into the table "S" of the root (tree-update
// spec §2.5), so WriteTree first counts it and then writes.
func WriteTree(s *jsoniter.Stream, tree *TreeNode) Statics {
	h := htmlPool.Get().(*staticHTML)
	defer h.free()
	h.countNode(tree)
	table, all := h.table()
	treeWriter{Stream: s, places: h.places}.node(tree, table)
	return Statics{Parts: all, Table: len(table)}
}

// treeWriter writes the keys of each object in the order of their text: 0, 1,
// 10, 11, 2, S, _k, d, m, s.
type treeWriter struct {
	*jsoniter.Stream
	places map[array]int // the index in the table, or -1; nil without a table
}

func (w treeWriter) node(n *TreeNode, table [][]string) {
	if n == nil {
		w.WriteNil()
		return
	}
	w.WriteObjectStart()
	for i := range min(10, len(n.Dynamics)) {
		w.slots(n.Dynamics, i)
	}
	if len(table) > 0 {
		w.field("S")
		w.WriteArrayStart()
		for i, parts := range table {
			w.comma(i)
			w.texts(parts)
		}
		w.WriteArrayEnd()
	}
	if n.AutoKey != "" {
		w.field("_k")
		w.WriteStringWithHTMLEscaped(n.AutoKey)
	}
	// A small list has no rows here, see RangeStreamState.
	if n.Range != nil && !n.Range.IsStreamMode() {
		w.field("d")
		w.value(n.Range.Items)
	}
	if n.Metadata != nil {
		w.field("m")
		w.WriteObjectStart()
		w.WriteObjectField("idKey")
		w.WriteStringWithHTMLEscaped(n.Metadata.IDKey)
		w.WriteObjectEnd()
	}
	if parts := n.html(); len(parts) > 0 {
		w.field("s")
		w.statics(parts)
	}
	w.WriteObjectEnd()
}

// html is the static HTML that a message has for the node. For a list, it is the
// HTML of each row.
func (tn *TreeNode) html() []string {
	if tn.Range != nil && len(tn.Range.Statics) > 0 {
		return tn.Range.Statics
	}
	return tn.Statics
}

// slots writes slot i, and then each slot whose number starts with i.
func (w treeWriter) slots(slots []any, i int) {
	if i >= len(slots) {
		return
	}
	if slots[i] != nil {
		w.field(PositionKey(i))
		w.value(slots[i])
	}
	if i > 0 && i*10 < len(slots) {
		for digit := range 10 {
			w.slots(slots, i*10+digit)
		}
	}
}

func (w treeWriter) value(v any) {
	switch v := v.(type) {
	case string:
		w.WriteStringWithHTMLEscaped(v)
	case *TreeNode:
		w.node(v, nil)
	case []string:
		w.texts(v)
	case []any:
		if v == nil {
			w.WriteNil()
			return
		}
		w.WriteArrayStart()
		for i, item := range v {
			w.comma(i)
			w.value(item)
		}
		w.WriteArrayEnd()
	case map[string]any:
		w.object(v)
	default:
		w.WriteVal(v)
	}
}

func (w treeWriter) object(m map[string]any) {
	var few [16]string
	names := few[:0]
	for name := range m {
		names = append(names, name)
	}
	slices.Sort(names)
	w.WriteObjectStart()
	for _, name := range names {
		w.field(name)
		if parts, ok := m[name].([]string); ok && name == "s" {
			w.statics(parts)
		} else {
			w.value(m[name])
		}
	}
	w.WriteObjectEnd()
}

func (w treeWriter) statics(parts []string) {
	if len(parts) > 0 {
		if i, ok := w.places[arrayOf(parts)]; ok && i >= 0 {
			w.WriteInt(i)
			return
		}
	}
	w.texts(parts)
}

func (w treeWriter) texts(texts []string) {
	if texts == nil {
		w.WriteNil()
		return
	}
	w.WriteArrayStart()
	for i, text := range texts {
		w.comma(i)
		w.WriteStringWithHTMLEscaped(text)
	}
	w.WriteArrayEnd()
}

// field writes the name of the next field of an object.
func (w treeWriter) field(name string) {
	if b := w.Buffer(); b[len(b)-1] != '{' {
		w.WriteMore()
	}
	w.WriteObjectField(name)
}

// comma writes a comma before item i, but not before the first one.
func (w treeWriter) comma(i int) {
	if i > 0 {
		w.WriteMore()
	}
}

// staticHTML counts how often each static HTML occurs in one tree. All nodes that
// one part of a template makes share one array, so most nodes need no compare of
// texts.
type staticHTML struct {
	arrays []countedArray
	places map[array]int // the index in arrays, and after table() that in the table
	rows   int           // the static HTML of first rows, which never goes into the table
}

type countedArray struct {
	parts []string
	uses  int
}

type array struct {
	first *string
	len   int
}

func arrayOf(parts []string) array { return array{&parts[0], len(parts)} }

var htmlPool = sync.Pool{New: func() any { return &staticHTML{places: map[array]int{}} }}

func (h *staticHTML) free() {
	clear(h.arrays)
	h.arrays, h.rows = h.arrays[:0], 0
	clear(h.places)
	htmlPool.Put(h)
}

func (h *staticHTML) countNode(n *TreeNode) {
	if n == nil {
		return
	}
	h.count(n.html())
	for _, v := range n.Dynamics {
		h.countValue(v)
	}
	if n.Range != nil {
		h.countValue(n.Range.Items)
	}
}

func (h *staticHTML) countValue(v any) {
	switch v := v.(type) {
	case *TreeNode:
		h.countNode(v)
	case []any:
		if len(v) > 2 && v[0] == "a" {
			if parts, ok := v[2].([]string); ok && len(parts) > 0 {
				h.rows++
			}
		}
		for _, item := range v {
			h.countValue(item)
		}
	case map[string]any:
		for name, value := range v {
			if parts, ok := value.([]string); ok && name == "s" {
				h.count(parts)
			} else {
				h.countValue(value)
			}
		}
	}
}

func (h *staticHTML) count(parts []string) {
	if len(parts) == 0 {
		return
	}
	i, ok := h.places[arrayOf(parts)]
	if !ok {
		i = len(h.arrays)
		h.arrays = append(h.arrays, countedArray{parts: parts})
		h.places[arrayOf(parts)] = i
	}
	h.arrays[i].uses++
}

// table returns the static HTML that occurs more than once, in the order of its
// text, so that the same tree always gives the same message. all counts each place.
func (h *staticHTML) table() (table [][]string, all int) {
	all = h.rows
	slices.SortFunc(h.arrays, func(a, b countedArray) int { return slices.Compare(a.parts, b.parts) })
	for rest := h.arrays; len(rest) > 0; {
		same, uses := 0, 0
		for ; same < len(rest) && slices.Equal(rest[same].parts, rest[0].parts); same++ {
			uses += rest[same].uses
		}
		all += uses
		place := -1
		if uses > 1 {
			place = len(table)
			table = append(table, rest[0].parts)
		}
		for _, a := range rest[:same] {
			h.places[arrayOf(a.parts)] = place
		}
		rest = rest[same:]
	}
	return table, all
}
