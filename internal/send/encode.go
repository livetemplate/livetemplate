package send

import (
	"bytes"

	"github.com/livetemplate/livetemplate/internal/build"
	"github.com/livetemplate/livetemplate/internal/jsonutil"
)

// Encode writes a message in the form of [UpdateResponse], and counts its
// static HTML. meta is nil for an update that answers no action, title is nil
// if it did not change, and number is 0 without WithInspect.
func Encode(tree *build.TreeNode, meta *ResponseMetadata, title *string, number uint64) (message []byte, statics build.Statics, err error) {
	s := jsonutil.API.BorrowStream(nil)
	defer jsonutil.API.ReturnStream(s)
	s.WriteRaw(`{"tree":`)
	statics = build.WriteTree(s, tree)
	if meta != nil {
		s.WriteRaw(`,"meta":`)
		s.WriteVal(meta)
	}
	if title != nil {
		s.WriteRaw(`,"title":`)
		s.WriteStringWithHTMLEscaped(*title)
	}
	if tree != nil && len(tree.Statics) > 0 {
		s.WriteRaw(`,"wire":`)
		s.WriteInt(Wire)
	}
	if number != 0 {
		s.WriteRaw(`,"number":`)
		s.WriteUint64(number)
	}
	s.WriteObjectEnd()
	return bytes.Clone(s.Buffer()), statics, s.Error
}
