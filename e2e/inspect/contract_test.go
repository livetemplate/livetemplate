package inspect

import (
	"encoding/json"
	"fmt"
	"net/http"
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
		s.waitToBrowser(t, mark, 10*time.Second)
	}

	api := "http://127.0.0.1:" + port + "/inspect/"
	var list inspect.Updates
	for range 50 { // core records an update after its send
		if getJSON(t, api+"updates", &list); len(list.List) >= 5 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	records := make([]inspect.Record, len(list.List))
	for i, u := range list.List {
		getJSON(t, fmt.Sprintf("%supdates/%d", api, u.ID), &records[i])
	}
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
	if green != 4 || red != 48 {
		t.Errorf("%d green and %d red lines, want 4 and 48", green, red)
	}
	for _, stage := range []string{"click", "up"} {
		if p := records[0].Stages[stage].Data; !p.None || p.Source != inspect.SourceCore {
			t.Errorf("update 1 has the value %+v for %s, want None from core", p, stage)
		}
	}

	// The page of the same app shows these records, and no example data.
	id := records[3].ID
	html := openPage(t, ctx, s, fmt.Sprintf("http://host.docker.internal:%s/inspect/#u%d-up", port, id), "#sheet h2", 1280, 800)
	contains(t, html, "4 of 52 lines are green", "action: <b>tidy</b>", "27", "102 bytes", "core</span>")
	openStages(t, ctx, s, "http://host.docker.internal:"+port+"/inspect/", id, saved["example"].Catalogue.Stages)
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
