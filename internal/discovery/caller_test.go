package discovery_test

import (
	"strings"
	"testing"

	"github.com/livetemplate/livetemplate"
)

// TestNewFindsTemplatesBesideCaller calls New from a package that is not in the
// folder of livetemplate. A test in the root package cannot tell the folder of the
// library from the folder of the caller.
func TestNewFindsTemplatesBesideCaller(t *testing.T) {
	t.Chdir(t.TempDir()) // so that the fallback finds nothing
	tmpl, err := livetemplate.New("page")
	if err != nil {
		t.Fatal(err)
	}
	var page strings.Builder
	if err := tmpl.Execute(&page, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(page.String(), "found beside the caller") {
		t.Errorf("the page is %s", page.String())
	}
}
