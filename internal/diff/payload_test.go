package diff

import "testing"

// exemplarShape keeps the structure and drops the values.
func TestExemplarShape(t *testing.T) {
	in := &TreeNode{Statics: []string{"<p>", "|", "</p>"}, Dynamics: []interface{}{
		"secret value", &TreeNode{Statics: []string{"<b>", "</b>"}, Dynamics: []interface{}{"inner value"}}, nil,
	}}
	out := exemplarShape(in)
	inner, ok := out.Dynamics[1].(*TreeNode)
	if out.Dynamics[0] != nil || !ok || inner.Dynamics[0] != nil || out.Dynamics[2] != nil || len(inner.Statics) != 2 {
		t.Errorf("want the statics and the parts, without a value: %#v", out)
	}
}
