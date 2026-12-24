package inspect

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"
)

// TestPlantedFaults plants one bug at a time in Build, Diff, Encode or Retain, and
// runs the tests of core that read the record of an update. A line of the contract
// is worth something only when a bug makes it red.
func TestPlantedFaults(t *testing.T) {
	const (
		list   = "internal/diff/list.go"
		small  = "internal/diff/small.go"
		encode = "internal/build/encode.go"
	)
	two := make(chan struct{}, 2) // builds at the same time
	for _, f := range []struct {
		name    string
		red     string // a line of the contract, or a stage whose check must fail
		rule    string // the rule that the fault of Diff or Encode must have
		changes []change
	}{
		{"no new order when a row is gone", "diff", "l4", []change{{list, "if stays && at < last {", "if stays && at < last && len(l.newKeys)-len(l.added) == len(l.oldKeys) {"}}},
		{"two texts of one length are equal", "diff", "c3", []change{
			{small, "return maphash.String(seed, v.(string))", "return uint64(len(v.(string)))"},
			{"internal/diff/helpers_compare.go", "return ok && av == bv\n\tcase *TreeNode", "return ok && len(av) == len(bv)\n\tcase *TreeNode"},
		}},
		{"an update of a row leaves out slot 3", "diff", "l2", []change{{small, "if isPart || textHash(v) != hashes[0] {", "if i != 3 && (isPart || textHash(v) != hashes[0]) {"}}},
		{"no row is removed", "diff", "l1", []change{{list, "for _, k := range gone {", "for _, k := range gone[:0] {"}}},
		{"the key and the hash of a row skip its last slot", "diff", "l2", []change{
			{"internal/keys/hash.go", "range dynamics {", "range dynamics[:max(0, len(dynamics)-1)] {"},
			{small, "\tfor _, v := range node.Dynamics {\n\t\tif part, ok := v.(*TreeNode); ok {\n\t\t\t_ =", "\tfor _, v := range node.Dynamics[:max(0, len(node.Dynamics)-1)] {\n\t\tif part, ok := v.(*TreeNode); ok {\n\t\t\t_ ="},
		}},
		{"a row goes after the wrong row", "diff", "l3", []change{{list, `{"i", l.newKeys[i-1], rows[i]}`, `{"i", l.oldKeys[0], rows[i]}`}}},
		{"Encode loses slot 1", "encode", "", []change{{"page.go", "\tmessage, statics, err := send.Encode(c.tree,", "\ttree := *c.tree\n\tif tree.Dynamics = append([]any(nil), tree.Dynamics...); len(tree.Dynamics) > 1 {\n\t\ttree.Dynamics[1] = nil\n\t}\n\tmessage, statics, err := send.Encode(&tree,"}}},
		{"the encoder loses slot 2 of each node", "encode", "", []change{{encode, "if slots[i] != nil {", "if slots[i] != nil && i != 2 {"}}},
		{"each part gets number 0 in the table", "encode", "i1", []change{{encode, "place = len(table)", "place = 0"}}},
		{"HTML that occurs one time goes into the table", "encode: rules i", "", []change{{encode, "if uses > 1 {", "if uses > 0 {"}}},
		{"Build loses the rows of a list", "build: rules n", "", []change{{"internal/parse/recorder.go", "up.rows = append(up.rows, n)", "if len(n.Statics) == 0 || !strings.Contains(n.Statics[0], \"<li\") {\n\t\t\tup.rows = append(up.rows, n)\n\t\t}"}}},
		{"no key is one value", "build: rules k", "", []change{{"internal/parse/keys.go", `return i, ok && rest == ""`, `return i, false && ok && rest == ""`}}},
		{"an update of a row has a value that did not change", "reason of extra data", "", []change{{small, "if isPart || textHash(v) != hashes[0] {", "if true {"}}},
		{"no list becomes small", "retain: rules q", "", []change{{"internal/diff/transition.go", `return "q5", 0`, `return "q4", 0`}}},
	} {
		t.Run(f.name, func(t *testing.T) {
			t.Parallel()
			overlay := plant(t, f.changes...)
			two <- struct{}{}
			defer func() { <-two }()
			cmd := exec.Command("go", "test", "-count=1", "-vet=off", "-overlay="+overlay, "-run", "^(TestInspectServerLines|TestInspectMoreExamples|TestChecksFixtures)$", ".")
			cmd.Dir = "../.."
			out, err := cmd.CombinedOutput()
			if err == nil {
				t.Fatalf("no test failed")
			}
			says := string(out)
			if !strings.Contains(says, "the check of "+f.red+" is &{OK:false") && !strings.Contains(says, f.red+": update") && !strings.Contains(says, f.red+": check: update") {
				t.Errorf("%s is not red. The tests say:\n%s", f.red, says)
			}
			if fault := fmt.Sprintf("the fault is &{Stage:%s Rule:%s ", f.red, f.rule); (f.red == "diff" || f.red == "encode") && !strings.Contains(says, fault) {
				t.Errorf("no record says %q. The tests say:\n%s", fault, says)
			}
		})
	}
}
