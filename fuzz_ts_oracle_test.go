package livetemplate

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/livetemplate/livetemplate/internal/fuzz/app"
	"github.com/livetemplate/livetemplate/internal/fuzz/invariants"
	"github.com/livetemplate/livetemplate/internal/fuzz/mutations"
	"github.com/livetemplate/livetemplate/internal/send"
	"pgregory.net/rapid"
)

var (
	globalTSOracle     *invariants.TypeScriptOracle
	globalTSOracleOnce sync.Once
	globalTSOracleErr  error
)

// getTSOracle returns the shared TypeScript oracle, initializing it if needed.
func getTSOracle(t *testing.T) *invariants.TypeScriptOracle {
	globalTSOracleOnce.Do(func() {
		clientDir, err := invariants.FindClientDir()
		if err != nil {
			globalTSOracleErr = err
			return
		}
		globalTSOracle, globalTSOracleErr = invariants.NewTypeScriptOracle(clientDir)
	})

	if globalTSOracleErr != nil && invariants.OracleRequired() {
		t.Fatalf("TypeScript oracle not available: %v", globalTSOracleErr)
	}
	if globalTSOracleErr != nil {
		t.Skipf("TypeScript oracle not available: %v", globalTSOracleErr)
	}

	return globalTSOracle
}

// TestMain sets up and tears down global test resources.
func TestMain(m *testing.M) {
	code := m.Run()

	// Cleanup: close the TypeScript oracle if it was started
	if globalTSOracle != nil {
		if err := globalTSOracle.Close(); err != nil {
			fmt.Fprintf(os.Stderr, "warning: failed to close TypeScript oracle: %v\n", err)
		}
	}

	os.Exit(code)
}

// nestedRangeContentHashTemplate mirrors app.NestedRangeTemplate but keys items by
// data-item (an attribute the diff engine does NOT recognize), so both nesting
// levels fall to CONTENT-HASH keying instead of stable data-keys. That routes a
// content edit through remove+insert (a changed item's hash key is new, so it is
// not "kept") rather than the per-item ["u"] path — the path apps like checklistkit
// (data-item), devbox-dash (data-issue) and prereview's bank (data-ref) actually
// take. Suppressing the stream-mode transition for these nested-range-containing
// ranges (this change) moves them onto the differential path, so exercise it.
const nestedRangeContentHashTemplate = `<div class="tree-view">
{{range .Categories}}
    <div data-item="cat-{{.ID}}" class="category">
        <h3>{{.Name}}</h3>
        {{if .IsOpen}}
        <ul class="items">
        {{range .Items}}
            <li data-item="{{.ID}}" class="{{if .Complete}}done{{end}} priority-{{.Priority}}">
                <span class="title">{{.Title}}</span>
                {{if .Body}}<p class="body">{{.Body}}</p>{{end}}
            </li>
        {{else}}
            <li class="empty">No items in category</li>
        {{end}}
        </ul>
        {{end}}
    </div>
{{else}}
    <p class="empty">No categories</p>
{{end}}
</div>`

// TestFuzzNestedRanges_TSOracle validates that the real TypeScript client correctly
// applies the diffs produced for nested data-keyed ranges — the per-item ["u"]
// chains the framework now emits for kept-changed nested-range items. The
// Go-invariant TestFuzzNestedRanges_* checks the diff is minimal/valid; this checks
// the client APPLIES it without HTML divergence.
func TestFuzzNestedRanges_TSOracle(t *testing.T) {
	weights := mutations.NestedRangeWeights

	rapid.Check(t, func(rt *rapid.T) {
		seed := rapid.Int64().Draw(rt, "seed")
		numMutations := rapid.IntRange(20, 60).Draw(rt, "numMutations")

		rng := rand.New(rand.NewSource(seed))
		session := nestedRangeSession(rng, seed, numMutations, app.NestedRangeTemplate, weights)
		session.oracle = getTSOracle(t)
		session.run(t)
	})
}

// TestFuzzNestedRanges_UpdateHeavy_TSOracle biases toward content edits on kept
// items — the mutation shape that most exercises the new per-item ["u"] path
// (rather than structural add/remove/reorder) — validated through the client.
func TestFuzzNestedRanges_UpdateHeavy_TSOracle(t *testing.T) {
	weights := mutations.MutationWeights{
		UpdateItem:         0.40, // heavy content edits (kept-item ["u"] path)
		UpdateCategory:     0.20,
		ToggleExpand:       0.15,
		AddToCategory:      0.10,
		RemoveFromCategory: 0.10,
		ReorderWithin:      0.05,
	}

	rapid.Check(t, func(rt *rapid.T) {
		seed := rapid.Int64().Draw(rt, "seed")
		numMutations := rapid.IntRange(20, 60).Draw(rt, "numMutations")

		rng := rand.New(rand.NewSource(seed))
		session := nestedRangeSession(rng, seed, numMutations, app.NestedRangeTemplate, weights)
		session.oracle = getTSOracle(t)
		session.run(t)
	})
}

// TestFuzzNestedRangesContentHash_TSOracle validates the content-hash-keyed nested
// range (data-item, unrecognized by the diff engine → content-hash keys). This
// change suppresses the stream-mode transition for nested-range-containing ranges,
// moving these onto the differential path where a content edit becomes
// remove+insert (the item's hash key is new). Confirms the client applies that
// correctly — the shape real apps (checklistkit/devbox/prereview) use, which the
// id=-keyed nested fuzz above does not cover.
func TestFuzzNestedRangesContentHash_TSOracle(t *testing.T) {
	weights := mutations.NestedRangeWeights

	rapid.Check(t, func(rt *rapid.T) {
		seed := rapid.Int64().Draw(rt, "seed")
		numMutations := rapid.IntRange(20, 60).Draw(rt, "numMutations")

		rng := rand.New(rand.NewSource(seed))
		session := nestedRangeSession(rng, seed, numMutations, nestedRangeContentHashTemplate, weights)
		session.oracle, session.hashKeys = getTSOracle(t), true
		session.run(t)
	})
}

// normalizeHTMLForTest normalizes HTML for comparison.
// This removes all whitespace between tags to handle rendering differences.
func normalizeHTMLForTest(html string) string {
	// Trim leading/trailing whitespace
	html = strings.TrimSpace(html)
	// Normalize newlines to spaces
	html = strings.ReplaceAll(html, "\r\n", " ")
	html = strings.ReplaceAll(html, "\n", " ")
	html = strings.ReplaceAll(html, "\t", " ")
	// Collapse multiple spaces to single space
	for strings.Contains(html, "  ") {
		html = strings.ReplaceAll(html, "  ", " ")
	}
	// Remove ALL whitespace between tags
	for strings.Contains(html, "> <") {
		html = strings.ReplaceAll(html, "> <", "><")
	}
	// Remove whitespace after opening tags
	for strings.Contains(html, "> ") {
		html = strings.ReplaceAll(html, "> ", ">")
	}
	// Remove whitespace before closing tags
	for strings.Contains(html, " <") {
		html = strings.ReplaceAll(html, " <", "<")
	}
	return html
}

// TestFuzzAsyncLoading_TSOracle tests async loading using TypeScript oracle.
// Phase 6 fix: The diff algorithm now correctly includes statics when conditional
// branches change within range items.
func TestFuzzAsyncLoading_TSOracle(t *testing.T) {

	rapid.Check(t, func(rt *rapid.T) {
		seed := rapid.Int64().Draw(rt, "seed")
		numCycles := rapid.IntRange(15, 40).Draw(rt, "numCycles")

		rng := rand.New(rand.NewSource(seed))
		session := asyncSession(rng, seed, numCycles, app.AsyncTemplate, mutations.AsyncWeights)
		session.oracle = getTSOracle(t)
		session.run(t)
	})
}

// TestFuzzAsyncItemStates_TSOracle tests per-item async states using TypeScript oracle.
func TestFuzzAsyncItemStates_TSOracle(t *testing.T) {

	weights := mutations.MutationWeights{
		StartItemLoad:  0.20,
		FinishItemLoad: 0.15,
		SetItemError:   0.15,
		ClearItemError: 0.10,
		AppendSlice:    0.15,
		RemoveSlice:    0.10,
		UpdateItem:     0.10,
		StartLoading:   0.05,
	}

	rapid.Check(t, func(rt *rapid.T) {
		seed := rapid.Int64().Draw(rt, "seed")
		numCycles := rapid.IntRange(20, 50).Draw(rt, "numCycles")

		rng := rand.New(rand.NewSource(seed))
		session := asyncSession(rng, seed, numCycles, app.AsyncTemplate, weights)
		session.oracle = getTSOracle(t)
		session.run(t)
	})
}

// TestFuzzAsyncOptimistic_TSOracle tests optimistic updates using TypeScript oracle.
func TestFuzzAsyncOptimistic_TSOracle(t *testing.T) {

	weights := mutations.MutationWeights{
		OptimisticUpdate: 0.25,
		RollbackUpdate:   0.15,
		StartItemLoad:    0.10,
		FinishItemLoad:   0.10,
		SetItemError:     0.10,
		AppendSlice:      0.15,
		UpdateItem:       0.10,
		StartLoading:     0.05,
	}

	rapid.Check(t, func(rt *rapid.T) {
		seed := rapid.Int64().Draw(rt, "seed")
		numCycles := rapid.IntRange(20, 50).Draw(rt, "numCycles")

		rng := rand.New(rand.NewSource(seed))
		session := asyncSession(rng, seed, numCycles, app.AsyncTemplate, weights)
		session.oracle = getTSOracle(t)
		session.run(t)
	})
}

// TestCloseAllModalBug_TSOracle is a regression test for issue #111.
// When close_all mutation closes multiple modals simultaneously, the diff operations
// must correctly handle the combined structural changes by falling back to full tree
// replacement when the insertion pattern is too complex.
func TestCloseAllModalBug_TSOracle(t *testing.T) {
	// Create initial state with 6 modals (mix of open and closed)
	// This reproduces the issue where 4 modals change from open to closed,
	// causing their content-based keys to change simultaneously.
	state := &app.ModalState{
		Modals: []app.Modal{
			{ID: "modal-1", Title: "Modal 1", Content: "Content 1", IsOpen: false, Priority: 1},
			{ID: "modal-2", Title: "Modal 2", Content: "Content 2", IsOpen: true, Priority: 2},
			{ID: "modal-3", Title: "Modal 3", Content: "Content 3", IsOpen: true, Priority: 3},
			{ID: "modal-4", Title: "Modal 4", Content: "Content 4", IsOpen: false, Priority: 4},
			{ID: "modal-5", Title: "Modal 5", Content: "Content 5", IsOpen: true, Priority: 5},
			{ID: "modal-6", Title: "Modal 6", Content: "Content 6", IsOpen: true, Priority: 6},
		},
		ActivePanel: "bottom",
	}

	fuzzSession{template: app.ModalTemplate, steps: 1, oracle: getTSOracle(t), state: func() any { return state.ToMap() }, change: func() []mutations.Mutation {
		m := mutations.Mutation{Type: mutations.MutCloseAll}
		return one(m, app.ApplyModalMutation(state, m))
	}}.run(t)
}

// TestFuzzModalUpdateWhileOpen_TSOracle tests modal updates using TypeScript oracle.
// Fixed in Phase 6b: Added data-modal-id attribute outside conditional in ModalTemplate
// to ensure each modal has a unique key even when closed.
//
// Fixed in issue #111: The close_all mutation bug where multiple items change their
// content-based keys simultaneously is now handled by detecting complex insertion
// patterns upfront and falling back to full tree replacement.
func TestFuzzModalUpdateWhileOpen_TSOracle(t *testing.T) {

	weights := mutations.MutationWeights{
		UpdateModal: 0.40,
		OpenModal:   0.15,
		CloseModal:  0.10,
		SwitchPanel: 0.15,
		TogglePanel: 0.10,
		AppendSlice: 0.05,
		CloseAll:    0.05,
	}

	rapid.Check(t, func(rt *rapid.T) {
		seed := rapid.Int64().Draw(rt, "seed")
		numCycles := rapid.IntRange(20, 50).Draw(rt, "numCycles")

		rng := rand.New(rand.NewSource(seed))
		session := modalSession(rng, seed, numCycles, app.ModalTemplate, weights)
		session.oracle = getTSOracle(t)
		session.run(t)
	})
}

// htmlEquivalent compares two HTML texts without their white space.
func htmlEquivalent(a, b string) bool { return normalizeHTMLForTest(a) == normalizeHTMLForTest(b) }

// onTheWire is the tree with the repeated static HTML in one table, as the live
// handler sends it.
func onTheWire(t testing.TB, tree map[string]any) map[string]any {
	t.Helper()
	b, err := json.Marshal(tree)
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]any
	if err := json.Unmarshal(b, &wire); err != nil {
		t.Fatal(err)
	}
	send.InternStatics(wire)
	return wire
}
