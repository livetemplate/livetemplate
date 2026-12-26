package inspect

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/livetemplate/livetemplate/inspect"
	"github.com/livetemplate/livetemplate/inspect/exampleapp"
)

// TestContract does the five updates in Chrome, reads what core recorded
// through the API, and judges each of the 52 lines. A green line must be as
// expected. A red line that is as expected must be marked green.
func TestContract(t *testing.T) {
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
	withoutPageID(t, &records[0])
	saved, err := exampleapp.Saved()
	if err != nil {
		t.Fatal(err)
	}
	results, err := inspect.Judge(inspect.Lines(), records, saved["example"].Records)
	if err != nil {
		t.Fatal(err)
	}
	green, red := 0, 0
	for _, r := range results {
		switch {
		case r.Problem != "":
			t.Errorf("%-22s %-4s %s", r.Name, r.Milestone, r.Problem)
		case r.Green:
			green++
			t.Logf("green         %-22s %s", r.Name, r.Milestone)
		default:
			red++
			t.Logf("expected red  %-22s %-4s missing: %s", r.Name, r.Milestone, r.Missing)
		}
	}
	t.Logf("%d lines are green, and %d are red as expected", green, red)
	for _, stage := range []string{"click", "up"} {
		if p := records[0].Stages[stage].Data; !p.None || p.Source != inspect.SourceCore {
			t.Errorf("update 1 has the value %+v for %s, want None from core", p, stage)
		}
	}

	// The page of the same app shows these records, and no example data.
	id := records[3].ID
	html := openPage(t, ctx, s, fmt.Sprintf("http://host.docker.internal:%s/inspect/#u%d-up", port, id), "#sheet h2", 1280, 800)
	contains(t, html, linesSay(), "action: <b>tidy</b>", "33", "125 bytes", "core</span>")
	openStages(t, ctx, s, "http://host.docker.internal:"+port+"/inspect/", id, saved["example"].Catalogue.Stages)
}

// withoutPageID takes the page id out of the first message in the record, because it is
// random. A client before the page id gets none.
func withoutPageID(t *testing.T, r *inspect.Record) {
	t.Helper()
	less := 0
	for _, name := range []string{"encode", "down"} {
		data := r.Stages[name].Data.Value
		if data == nil {
			continue
		}
		var fields map[string]any
		if err := json.Unmarshal(*data, &fields); err != nil {
			t.Fatal(err)
		}
		message := fields["Message"].(string)
		short := pageID.ReplaceAllString(message, "")
		less = len(message) - len(short)
		fields["Message"], fields["Bytes"] = short, fields["Bytes"].(float64)-float64(less)
		var err error
		if *data, err = json.Marshal(fields); err != nil {
			t.Fatal(err)
		}
	}
	if sizes := r.Sizes.Value; sizes != nil {
		for i := range *sizes {
			if size := &(*sizes)[i]; size.Label == "the rest" {
				size.Bytes -= less
			}
		}
	}
}

// linesSay is what the page says about the lines of the contract.
func linesSay() string {
	green := 0
	for _, l := range inspect.Lines() {
		if l.Green {
			green++
		}
	}
	return fmt.Sprintf("%d of %d lines are green", green, len(inspect.Lines()))
}

// TestRunningCopy opens a copy that already runs, at INSPECT_URL, the address
// of its page. The page must show each text in INSPECT_WANT (with commas
// between them), such as the two commits. INSPECT_WAIT gives a copy that
// updates itself the time to do so.
func TestRunningCopy(t *testing.T) {
	url := os.Getenv("INSPECT_URL")
	if url == "" {
		t.Skip("INSPECT_URL is not set")
	}
	wait := time.Duration(0)
	if w := os.Getenv("INSPECT_WAIT"); w != "" {
		var err error
		if wait, err = time.ParseDuration(w); err != nil {
			t.Fatal(err)
		}
	}
	ctx, s := startTabFor(t, wait+2*time.Minute, func() string { return "the server runs outside the test" })
	want := strings.Split(os.Getenv("INSPECT_WANT"), ",")
	var about string
	for deadline := time.Now().Add(wait); ; time.Sleep(5 * time.Second) {
		// The copy restarts when it updates, so a failed load is not an error yet.
		err := chromedp.Run(ctx, chromedp.Navigate("about:blank"), chromedp.Navigate(url), chromedp.WaitVisible("#about p", chromedp.ByQuery), chromedp.Text("#about", &about, chromedp.ByQuery))
		missing := slices.DeleteFunc(slices.Clone(want), func(w string) bool { return strings.Contains(about, w) })
		if err == nil && len(missing) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("after %s the page does not show %q: %v\n%s", wait, missing, err, about)
		}
	}

	// The app of the copy works, and its page gets the update.
	mark := s.mark()
	if err := chromedp.Run(ctx, chromedp.Navigate(strings.TrimSuffix(url, "inspect/")), chromedp.WaitVisible("ul", chromedp.ByQuery)); err != nil {
		t.Fatal(err)
	}
	s.waitToBrowser(t, mark)
	if err := chromedp.Run(ctx, chromedp.SendKeys(`input[name=text]`, "Ship it", chromedp.ByQuery), chromedp.Click(`form button`, chromedp.ByQuery),
		chromedp.WaitVisible(`li[data-key="3"]`, chromedp.ByQuery)); err != nil {
		t.Fatal(err)
	}
	html := openPage(t, ctx, s, url, "#loop", 1280, 800)
	contains(t, html, "action: <b>add</b>", "core</span>", "lines are green")
}

func getJSON(t *testing.T, url string, v any) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if err := json.NewDecoder(resp.Body).Decode(v); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: %s, %v", url, resp.Status, err)
	}
}
