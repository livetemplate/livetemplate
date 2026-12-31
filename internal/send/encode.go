package send

import (
	"bytes"

	"github.com/livetemplate/livetemplate/internal/build"
	"github.com/livetemplate/livetemplate/internal/jsonutil"
)

// Encode writes a message in the form of [UpdateResponse], and counts its
// static HTML. number is 0 without WithInspect.
func Encode(tree *build.TreeNode, cause Cause, outside Outside, number uint64) (message []byte, statics build.Statics, err error) {
	s := jsonutil.API.BorrowStream(nil)
	defer jsonutil.API.ReturnStream(s)
	s.WriteRaw(`{"tree":`)
	statics = build.WriteTree(s, tree)
	if cause.Reply != nil {
		s.WriteRaw(`,"meta":`)
		s.WriteVal(cause.Reply)
	}
	if outside.Title != nil {
		s.WriteRaw(`,"title":`)
		s.WriteStringWithHTMLEscaped(*outside.Title)
	}
	if len(outside.Tags) > 0 {
		s.WriteRaw(`,"tags":`)
		s.WriteVal(outside.Tags)
	}
	if tree != nil && len(tree.Statics) > 0 {
		s.WriteRaw(`,"wire":`)
		s.WriteInt(Wire)
	}
	if cause.Answers != 0 {
		s.WriteRaw(`,"answers":`)
		s.WriteUint64(cause.Answers)
	}
	if len(cause.Reset) > 0 {
		s.WriteRaw(`,"reset":`)
		s.WriteVal(cause.Reset)
	}
	if len(cause.Push) > 0 {
		s.WriteRaw(`,"push":`)
		s.WriteVal(cause.Push)
	}
	if cause.Read != nil {
		s.WriteRaw(`,"read":`)
		s.WriteVal(cause.Read)
	}
	if cause.Uploads {
		s.WriteRaw(`,"uploads":true`)
	}
	if cause.Order != 0 {
		s.WriteRaw(`,"order":`)
		s.WriteUint64(cause.Order)
	}
	if cause.Page != "" {
		s.WriteRaw(`,"page":`)
		s.WriteString(cause.Page)
	}
	if cause.Place != 0 {
		s.WriteRaw(`,"place":`)
		s.WriteUint64(cause.Place)
	}
	if cause.Address != "" {
		s.WriteRaw(`,"address":`)
		s.WriteStringWithHTMLEscaped(cause.Address)
	}
	if number != 0 {
		s.WriteRaw(`,"number":`)
		s.WriteUint64(number)
	}
	s.WriteObjectEnd()
	return bytes.Clone(s.Buffer()), statics, s.Error
}
