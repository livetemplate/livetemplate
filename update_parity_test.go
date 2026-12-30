package livetemplate

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"html/template"
	"strings"
	"testing"

	"github.com/livetemplate/livetemplate/internal/fuzz/generators"
	"github.com/livetemplate/livetemplate/internal/fuzz/invariants"
	"github.com/livetemplate/livetemplate/internal/send"
	"github.com/livetemplate/livetemplate/internal/testutil/partner"
	"pgregory.net/rapid"
)

// getSessionOracle is getTSOracle with a client that can keep a page open.
func getSessionOracle(t *testing.T) *invariants.TypeScriptOracle {
	t.Helper()
	oracle := getTSOracle(t)
	probe, err := oracle.OpenSession("")
	if errors.Is(err, invariants.ErrNoSession) {
		partner.Missing(t, "a client that can keep a page open")
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := probe.Close(); err != nil {
		t.Fatal(err)
	}
	return oracle
}

// TestFuzzUpdateParity draws a template and the states of a page. It gives the
// whole client each message of core, and compares the page and the HTML that
// the client rebuilds with html/template's page after each one. It compares the
// markup, what the fields show, and in a full page the title and the tags too.
//
// When it fails, it prints the shortest case that it finds as JSON. Save the
// case as testdata/wire/found-<name>.json with the repair, and run
// go test -run TestWireFixtures . -update. A saved case has no functions, so
// take each, byID and raw out of it.
func TestFuzzUpdateParity(t *testing.T) {
	t.Parallel()
	oracle := getSessionOracle(t)
	updates, onlyRows := 0, 0
	// Rapid draws 100 cases a round. A bug that needs two rare values can need
	// more than one round. With a fixed seed, each round is the same.
	rounds := 2
	if flag.Lookup("rapid.seed").Value.String() != "0" {
		rounds = 1
	}
	for range rounds {
		rapid.Check(t, func(rt *rapid.T) {
			c := generators.GenUpdateCase().Draw(rt, "case")
			n, inPlace := checkUpdateParity(rt, oracle, c)
			updates += n
			onlyRows += inPlace
		})
	}
	t.Logf("%d updates, and %d of them without the rows that stay", updates, onlyRows)
	// The whole page hides a wrong key. In about one update in five, Render leaves out the other rows.
	if onlyRows*20 < updates && !t.Failed() {
		t.Error("too few updates left out rows, so the test cannot find a wrong key")
	}
}

func checkUpdateParity(rt *rapid.T, oracle *invariants.TypeScriptOracle, c generators.UpdateCase) (updates, onlyRows int) {
	std := template.Must(template.New("page").Funcs(generators.UpdateFuncs).Parse(c.Template))
	tmpl, err := New("page", WithFuncs(generators.UpdateFuncs), WithParseText(c.Template))
	if err != nil {
		rt.Fatal(err)
	}
	page := tmpl.NewPage()
	var session *invariants.Session
	for i, state := range c.States {
		var want strings.Builder
		if err := std.Execute(&want, state); err != nil {
			rt.Fatal(err)
		}
		if session == nil {
			if session, err = oracle.OpenSession(want.String()); err != nil {
				rt.Fatal(err)
			}
			defer func() { _ = session.Close() }()
		}
		fail := func(why string, args ...any) {
			rt.Helper()
			rt.Fatalf("update %d: "+why+"\nthe case:\n%s", append(append([]any{i}, args...), foundJSON(c, i))...)
		}
		message, err := page.update(state, nil, send.Cause{Reply: &ResponseMetadata{Success: true}}, nil)
		if err != nil {
			fail("%v", err)
		}
		got, err := session.Apply(message, want.String())
		if err != nil {
			fail("%v\nmessage %s", err, message)
		}
		if len(got.Errors) > 0 {
			fail("the client logged errors %q\nmessage %s", got.Errors, message)
		}
		if got.Page != got.Want || got.HTML != got.Want {
			fail("the page is not html/template's\npage    %s\nrebuilt %s\nwant    %s\nmessage %s\nwarnings %q", got.Page, got.HTML, got.Want, message, got.Warnings)
		}
		if i > 0 {
			updates++
			if got.InPlace > 0 {
				onlyRows++
			}
		}
	}
	return updates, onlyRows
}

// foundJSON is the case up to the state that failed, as a found- file.
func foundJSON(c generators.UpdateCase, last int) string {
	file := wireFile{Name: "found-", Template: c.Template}
	for _, state := range c.States[:last+1] {
		raw, err := json.Marshal(state)
		if err != nil {
			return err.Error()
		}
		file.Steps = append(file.Steps, wireFileStep{State: raw})
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(file); err != nil {
		return err.Error()
	}
	return b.String()
}
