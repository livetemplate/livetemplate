package inspect

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/livetemplate/livetemplate/inspect"
)

// updatesOf waits until the app at api has n records, and gives them.
func updatesOf(t *testing.T, api string, n int) []inspect.Record {
	t.Helper()
	var list inspect.Updates
	for range 200 { // an update is in the list when the browser answered
		if getJSON(t, api+"updates", &list); len(list.List) >= n {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if len(list.List) != n {
		t.Fatalf("%d records, want %d", len(list.List), n)
	}
	records := make([]inspect.Record, n)
	for i, u := range list.List {
		getJSON(t, fmt.Sprintf("%supdates/%d", api, u.ID), &records[i])
	}
	return records
}

func verdict(r inspect.Record) string {
	if r.Verdict.Value == nil {
		return "none: " + r.Note
	}
	return *r.Verdict.Value
}

// TestPlantedBug622 builds the example with the bug of issue 622: the new order
// of the rows goes out only when no row goes and no row is new. The tool must
// find the wrong page, and must name the rule that did not apply.
func TestPlantedBug622(t *testing.T) {
	const file, right = "../../internal/diff/list.go", "if stays && at < last {"
	code, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(code), right) != 1 {
		t.Fatalf("%s has no %q, so this test plants no bug", file, right)
	}
	dir := t.TempDir()
	planted := filepath.Join(dir, "list.go")
	if err := os.WriteFile(planted, []byte(strings.Replace(string(code), right, "if stays && at < last && len(l.newKeys) == len(l.oldKeys) {", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	path, err := filepath.Abs(file)
	if err != nil {
		t.Fatal(err)
	}
	overlay, err := json.Marshal(map[string]any{"Replace": map[string]string{path: planted}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "overlay.json"), overlay, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOFLAGS", "-overlay="+filepath.Join(dir, "overlay.json"))

	port, _, log := startCommand(t)
	ctx, s := startTab(t, log.String)
	for _, u := range fiveUpdates("http://host.docker.internal:" + port + "/") {
		mark := s.mark()
		if err := chromedp.Run(ctx, u.acts...); err != nil {
			t.Fatalf("%s: %v", u.name, err)
		}
		s.waitToBrowser(t, mark)
	}
	records := updatesOf(t, "http://127.0.0.1:"+port+"/inspect/", 5)
	for i, r := range records {
		want := inspect.VerdictCorrect
		if i == 3 {
			want = inspect.VerdictWrong
		}
		if v := verdict(r); v != want {
			t.Errorf("update %d is %q, want %q: %+v", i+1, v, want, r.Differences)
		}
	}
	if d := records[3].Differences; len(d) != 1 || d[0].Kind != "place" || !strings.HasPrefix(d[0].Path, "ul > li[") {
		t.Errorf("the differences are %+v, want one row in the wrong place", d)
	}
	rules := *records[3].Stages["diff"].Rules["l"].Value
	i := slices.IndexFunc(rules, func(d inspect.Decision) bool { return d.Rule == "l4" })
	if i < 0 || rules[i].Applied || !rules[i].Stopped || !strings.Contains(rules[i].Because, `Row "2" is only in the old list`) {
		t.Errorf("the rules of the list are %+v, want l4 stopped, with row 2 in its reason", rules)
	}

	// The page of the tool shows the same.
	html := openPage(t, ctx, s, fmt.Sprintf("http://host.docker.internal:%s/inspect/#u%d-diff", port, records[3].ID), "#sheet h2", 1280, 800)
	contains(t, html, "The correct sequence is 3, 1", "is in the wrong place", "Diff did not make a change that was necessary.", "This change was necessary, and the rule did not apply.")
}
