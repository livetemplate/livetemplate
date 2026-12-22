package exampleapp

import (
	"bytes"
	"flag"
	"os"
	"strings"
	"testing"

	"github.com/livetemplate/livetemplate/inspect"
)

var update = flag.Bool("update", false, "write the text of the saved records")

// TestWriteText compares the text of the ten saved records with a file, which
// is also the example of the log for a reader.
func TestWriteText(t *testing.T) {
	const file = "testdata/text.golden"
	saved, err := Saved()
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	for _, name := range []string{"example", "bug-622"} {
		b.WriteString("# " + name + "\n\n")
		for _, r := range saved[name].Records {
			if err := inspect.WriteText(&b, saved[name].Catalogue.Stages, r, false); err != nil {
				t.Fatal(err)
			}
			b.WriteString("\n")
		}
	}
	bug := saved["bug-622"]
	b.WriteString("# bug-622, update 4, all rules\n\n")
	if err := inspect.WriteText(&b, bug.Catalogue.Stages, bug.Records[3], true); err != nil {
		t.Fatal(err)
	}
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, b.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(b.Bytes(), want) {
		t.Errorf("the text differs from %s. Run with -update if the change is expected.\n%s", file, b.String())
	}

	var short bytes.Buffer
	if err := inspect.WriteText(&short, bug.Catalogue.Stages, bug.Records[3], false); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"THE PAGE IS WRONG", "l4 NOT sent", `row "2" is only in the old list`} {
		if !strings.Contains(short.String(), want) {
			t.Errorf("the text of update 4 does not have %q:\n%s", want, short.String())
		}
	}
	for _, r := range append(saved["example"].Records, bug.Records...) {
		for _, all := range []bool{false, true} {
			var b bytes.Buffer
			if err := inspect.WriteText(&b, bug.Catalogue.Stages, r, all); err != nil {
				t.Fatal(err)
			}
			for _, value := range []string{"Today", "Ship it", "Review PR", "Write docs", "(done)"} {
				if strings.Contains(b.String(), value) {
					t.Errorf("the text has the value %q:\n%s", value, b.String())
				}
			}
		}
	}
}
