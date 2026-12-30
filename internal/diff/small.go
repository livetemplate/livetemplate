package diff

import (
	"encoding/binary"
	"hash/maphash"
	"slices"

	"github.com/livetemplate/livetemplate/internal/build"
)

// The small form of a list has hashes in place of its rows, see
// build.RangeStreamState. No hash leaves the process.

// small makes the small form of the rows of a list, which keepRule allows.
func small(rd *RangeData) *RangeStreamState {
	s := &RangeStreamState{Keys: rd.Keys}
	if !rd.HashKeys {
		s.Exemplar = exemplarShape(rd.Items[0].(*TreeNode))
	}
	for i, item := range rd.Items {
		s.Hashes = appendHashes(s.Hashes, s, item.(*TreeNode), rd.KeySlot)
		if i == 0 {
			s.Hashes = slices.Grow(s.Hashes, len(s.Hashes)*(len(rd.Items)-1))
		}
	}
	return s
}

// hashesOf returns the hashes of the row at a place of the list.
func hashesOf(s *RangeStreamState, at int) []uint64 {
	n := len(s.Hashes) / len(s.Keys)
	return s.Hashes[at*n : (at+1)*n]
}

// appendHashes appends the hashes of one row, as s has them: one for each text,
// or one for the full row when s has no shape.
func appendHashes(out []uint64, s *RangeStreamState, row *TreeNode, skip int) []uint64 {
	if s.Exemplar == nil {
		return append(out, rowHash(row))
	}
	return appendTextHashes(out, row, skip)
}

func appendTextHashes(out []uint64, node *TreeNode, skip int) []uint64 {
	for i, v := range node.Dynamics {
		if part, ok := v.(*TreeNode); ok {
			out = appendTextHashes(out, part, -1)
		} else if i != skip {
			out = append(out, textHash(v))
		}
	}
	return out
}

// textHash gives the hash of a text. A row that was in the server copy can have the sum in
// place of the text, and the sum has the same hash.
func textHash(v interface{}) uint64 {
	if sum, ok := v.(build.TextSum); ok {
		return sum.Hash()
	}
	return maphash.String(build.Seed, v.(string))
}

func rowHash(row *TreeNode) uint64 {
	var h maphash.Hash
	h.SetSeed(build.Seed)
	writeNode(&h, row)
	return h.Sum64()
}

// writeNode writes each text with its length, so that two rows never give the
// same bytes.
func writeNode(h *maphash.Hash, node *TreeNode) {
	writeTexts(h, node.Statics)
	writeLen(h, len(node.Dynamics))
	for _, v := range node.Dynamics {
		if part, ok := v.(*TreeNode); ok {
			_ = h.WriteByte(1)
			writeNode(h, part)
		} else if text, ok := v.(string); ok && len(text) <= build.LongText {
			_ = h.WriteByte(0)
			writeText(h, text)
		} else { // a long text, or its sum
			_ = h.WriteByte(2)
			writeLen(h, int(textHash(v)))
		}
	}
	if node.Range == nil {
		_ = h.WriteByte(0)
		return
	}
	_ = h.WriteByte(1)
	writeTexts(h, node.Range.Statics)
	writeLen(h, len(node.Range.Items))
	for _, item := range node.Range.Items {
		writeNode(h, item.(*TreeNode))
	}
}

func writeTexts(h *maphash.Hash, texts []string) {
	writeLen(h, len(texts))
	for _, s := range texts {
		writeText(h, s)
	}
}

func writeText(h *maphash.Hash, s string) {
	writeLen(h, len(s))
	_, _ = h.WriteString(s)
}

func writeLen(h *maphash.Hash, n int) {
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], uint64(n))
	_, _ = h.Write(b[:])
}

// sameHTML reports whether two rows have the same static HTML at each depth. A
// text can be different or empty.
func sameHTML(a, b *TreeNode) bool {
	if ownHTMLChanged(a, b) || a.Range != nil && !slices.Equal(a.Range.Statics, b.Range.Statics) {
		return false
	}
	for i, v := range a.Dynamics {
		partA, isA := v.(*TreeNode)
		partB, isB := b.Dynamics[i].(*TreeNode)
		if isA != isB || isA && !sameHTML(partA, partB) {
			return false
		}
	}
	return true
}

// updateSmallRows sends the values whose hash changed. ok is false when a row
// has the key of another row, which only a hash as key can do.
//
// It also leaves the small form of the new list for Retain. That is the old
// form until a row differs or moves, so a list without a change needs no memory.
func updateSmallRows(l *list, ops []interface{}) (_ []interface{}, ok bool) {
	old := l.old.StreamState
	skip := l.new.KeySlot
	next := len(l.newKeys) > 0 && l.old.HashKeys == l.new.HashKeys // it can be made
	var made, buf []uint64                                         // made is nil while the rows are the first old rows
	for i, key := range l.newKeys {
		at, stays := l.oldAt[key]
		if !stays && !next {
			continue
		}
		row := l.new.Items[i].(*TreeNode)
		same := old.Exemplar == nil || sameHTML(old.Exemplar, row)
		next = next && same
		if same {
			buf = appendHashes(buf[:0], old, row, skip)
		}
		equal := stays && same && slices.Equal(buf, hashesOf(old, at))
		if next && made == nil && (!equal || at != i) {
			made = append(make([]uint64, 0, len(buf)*len(l.newKeys)), old.Hashes[:i*len(buf)]...)
		}
		if next && made != nil {
			made = append(made, buf...)
		}
		if !stays || equal {
			continue
		}
		if old.Exemplar == nil {
			return nil, false
		}
		if changes, _ := changedValues(old.Exemplar, row, skip, hashesOf(old, at)); changes != nil {
			ops = append(ops, []interface{}{"u", key, changes})
		}
	}
	switch {
	case !next:
	case made == nil && len(l.newKeys) == len(l.oldKeys):
		l.new.Next = old
	default:
		if made == nil { // the last rows are gone
			made = slices.Clone(old.Hashes[:len(old.Hashes)/len(old.Keys)*len(l.newKeys)])
		}
		l.new.Next = &RangeStreamState{Keys: l.newKeys, Hashes: made, Exemplar: old.Exemplar}
	}
	return ops, true
}

// changedValues gives the values of a row whose hash is not in hashes, which
// has the hashes of the old row. It also returns the hashes after those of shape.
func changedValues(shape, row *TreeNode, skip int, hashes []uint64) (out *TreeNode, _ []uint64) {
	set := func(i int, v interface{}) {
		if out == nil {
			out = &TreeNode{}
			out.GrowDynamics(len(row.Dynamics))
		}
		out.SetDynamic(i, v)
	}
	for i, v := range row.Dynamics {
		known := shape.Dynamics[i]
		knownPart, wasPart := known.(*TreeNode)
		part, isPart := v.(*TreeNode)
		switch {
		case wasPart && isPart && !ownHTMLChanged(knownPart, part):
			var inside *TreeNode
			if inside, hashes = changedValues(knownPart, part, -1, hashes); inside != nil {
				set(i, inside)
			}
		case wasPart:
			set(i, v)
			hashes = hashes[countTexts(knownPart):]
		case i == skip && !isPart:
		case i == skip:
			set(i, v)
		default:
			if isPart || textHash(v) != hashes[0] {
				set(i, v)
			}
			hashes = hashes[1:]
		}
	}
	return out, hashes
}

// countTexts counts the texts of a part of the page.
func countTexts(shape *TreeNode) (n int) {
	for _, v := range shape.Dynamics {
		if part, ok := v.(*TreeNode); ok {
			n += countTexts(part)
		} else {
			n++
		}
	}
	return n
}
