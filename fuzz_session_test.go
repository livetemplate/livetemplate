package livetemplate

import (
	"math/rand"
	"testing"

	"github.com/livetemplate/livetemplate/internal/fuzz/app"
	"github.com/livetemplate/livetemplate/internal/fuzz/generators"
	"github.com/livetemplate/livetemplate/internal/fuzz/invariants"
	"github.com/livetemplate/livetemplate/internal/fuzz/mutations"
)

// fuzzSession changes the state of a page step by step, and examines the message
// of each step.
type fuzzSession struct {
	template string
	seed     int64
	steps    int
	state    func() any
	change   func() []mutations.Mutation  // changes the state; none if this step has no change
	oracle   *invariants.TypeScriptOracle // the real client applies each message; nil: not
	hashKeys bool                         // the key of a row is a hash of its content, so it changes
}

func (s fuzzSession) run(t *testing.T) {
	t.Helper()
	tmpl, err := New("fuzz", WithParseText(s.template))
	if err != nil {
		t.Fatalf("the template does not parse: %v\n%s", err, s.template)
	}
	page, verifier := tmpl.NewPage(), invariants.NewVerifier(s.seed)
	shown := map[string]any{} // what the client has
	var old *treeNode
	for step := 0; step <= s.steps; step++ {
		if step > 0 {
			done := s.change()
			if len(done) == 0 {
				continue
			}
			for _, m := range done {
				verifier.RecordMutation(m)
			}
		}
		state := s.state()
		full, err := tmpl.program.Update(tmpl.data(state, nil, nil, false), nil, false)
		if err != nil {
			t.Fatalf("step %d (seed=%d): %v\nstate: %s", step, s.seed, err, mustJSON(state))
		}
		message, err := wireTo(page, state)
		if err != nil {
			t.Fatalf("step %d (seed=%d): %v", step, s.seed, err)
		}
		was := old
		if s.hashKeys {
			was = nil
		}
		if err := verifier.VerifyAll(was, full.Tree, message, state, step == 0); err != nil {
			t.Fatalf("step %d: %v\nstate: %s\nmessage: %s", step, err, mustJSON(state), mustJSON(message))
		}
		old = full.Tree
		if s.oracle == nil {
			continue
		}
		response, err := s.oracle.ApplyDiffRaw(shown, message)
		if err != nil {
			t.Fatalf("step %d (seed=%d): the client returns %v", step, s.seed, err)
		}
		shown, _ = response.Tree.(map[string]any)
		want, err := htmlOf(invariants.TreeToMap(full.Tree))
		if err != nil {
			t.Fatal(err)
		}
		if !htmlEquivalent(response.HTML, want) {
			t.Fatalf("step %d (seed=%d): the client shows\n  %s\nwant\n  %s\nmessage: %s\nthe client has: %s", step, s.seed, normalizeHTMLForTest(response.HTML), normalizeHTMLForTest(want), mustJSON(message), mustJSON(shown))
		}
	}
}

// one is the change of a step with one mutation, which can be impossible for the
// present state.
func one(m mutations.Mutation, err error) []mutations.Mutation {
	if err != nil {
		return nil
	}
	return []mutations.Mutation{m}
}

func runFuzzSession(t *testing.T, rng *rand.Rand, seed int64, steps int, template string, shape *generators.StateShape) {
	t.Helper()
	runFuzzSessionWithWeights(t, rng, seed, steps, template, shape, mutations.DefaultWeights)
}

func runFuzzSessionWithWeights(t *testing.T, rng *rand.Rand, seed int64, steps int, template string, shape *generators.StateShape, weights mutations.MutationWeights) {
	t.Helper()
	runBurstFuzzSession(t, rng, seed, steps, 1, template, shape, weights)
}

// runBurstFuzzSession makes burst mutations before each message.
func runBurstFuzzSession(t *testing.T, rng *rand.Rand, seed int64, steps, burst int, template string, shape *generators.StateShape, weights mutations.MutationWeights) {
	t.Helper()
	state := generators.GenStateSimple(rng, shape)
	fuzzSession{template: template, seed: seed, steps: steps, state: func() any { return state }, change: func() (done []mutations.Mutation) {
		for range burst {
			m := genMutationSimple(rng, shape, state, weights)
			if next, err := mutations.Apply(state, m); err == nil {
				state, done = next, append(done, m)
			}
		}
		return done
	}}.run(t)
}

func runAppFuzzSession(t *testing.T, rng *rand.Rand, seed int64, steps int, template string, weights mutations.MutationWeights) {
	t.Helper()
	runBurstAppFuzzSession(t, rng, seed, steps, 1, template, weights)
}

func runBurstAppFuzzSession(t *testing.T, rng *rand.Rand, seed int64, steps, burst int, template string, weights mutations.MutationWeights) {
	t.Helper()
	state := app.GenAppState(rng)
	fuzzSession{template: template, seed: seed, steps: steps, state: func() any { return state.ToMap() }, change: func() (done []mutations.Mutation) {
		for range burst {
			m := app.GenMutation(rng, state, weights)
			done = append(done, one(m, app.ApplyMutation(state, m))...)
		}
		return done
	}}.run(t)
}

// runUndoRedoSession takes back half of the changes before the message.
func runUndoRedoSession(t *testing.T, rng *rand.Rand, seed int64, steps int) {
	t.Helper()
	state := app.GenAppState(rng)
	fuzzSession{template: app.AppTemplate, seed: seed, steps: steps, state: func() any { return state.ToMap() }, change: func() []mutations.Mutation {
		saved, m := state.Clone(), app.GenMutation(rng, state, mutations.AppOperationsWeights)
		done := one(m, app.ApplyMutation(state, m))
		if rng.Float32() > 0.5 {
			state = saved
		}
		return done
	}}.run(t)
}

func runNestedRangeFuzzSession(t *testing.T, rng *rand.Rand, seed int64, steps int, weights mutations.MutationWeights) {
	t.Helper()
	nestedRangeSession(rng, seed, steps, app.NestedRangeTemplate, weights).run(t)
}

func nestedRangeSession(rng *rand.Rand, seed int64, steps int, template string, weights mutations.MutationWeights) fuzzSession {
	state := app.GenNestedRangeState(rng)
	return fuzzSession{template: template, seed: seed, steps: steps, state: func() any { return state.ToMap() }, change: func() []mutations.Mutation {
		m := app.GenNestedRangeMutation(rng, state, weights)
		return one(m, app.ApplyNestedRangeMutation(state, m))
	}}
}

func runPaginationFuzzSession(t *testing.T, rng *rand.Rand, seed int64, steps int, template string, weights mutations.MutationWeights) {
	t.Helper()
	state := app.GenPaginatedState(rng)
	app.DeriveVisibleItems(state)
	fuzzSession{template: template, seed: seed, steps: steps, state: func() any { return state.ToMap() }, change: func() []mutations.Mutation {
		m := app.GenPaginationMutation(rng, state, weights)
		err := app.ApplyPaginationMutation(state, m)
		app.DeriveVisibleItems(state)
		return one(m, err)
	}}.run(t)
}

func runModalFuzzSession(t *testing.T, rng *rand.Rand, seed int64, steps int, template string, weights mutations.MutationWeights) {
	t.Helper()
	modalSession(rng, seed, steps, template, weights).run(t)
}

func modalSession(rng *rand.Rand, seed int64, steps int, template string, weights mutations.MutationWeights) fuzzSession {
	state := app.GenModalState(rng)
	return fuzzSession{template: template, seed: seed, steps: steps, state: func() any { return state.ToMap() }, change: func() []mutations.Mutation {
		m := app.GenModalMutation(rng, state, weights)
		return one(m, app.ApplyModalMutation(state, m))
	}}
}

func runFormFuzzSession(t *testing.T, rng *rand.Rand, seed int64, steps int, template string, weights mutations.MutationWeights) {
	t.Helper()
	state := app.GenFormState(rng)
	fuzzSession{template: template, seed: seed, steps: steps, state: func() any { return state.ToMap() }, change: func() []mutations.Mutation {
		m := app.GenFormMutation(rng, state, weights)
		return one(m, app.ApplyFormMutation(state, m))
	}}.run(t)
}

func runAsyncFuzzSession(t *testing.T, rng *rand.Rand, seed int64, steps int, template string, weights mutations.MutationWeights) {
	t.Helper()
	asyncSession(rng, seed, steps, template, weights).run(t)
}

func asyncSession(rng *rand.Rand, seed int64, steps int, template string, weights mutations.MutationWeights) fuzzSession {
	state := app.GenAsyncState(rng)
	return fuzzSession{template: template, seed: seed, steps: steps, state: func() any { return state.ToMap() }, change: func() []mutations.Mutation {
		m := app.GenAsyncMutation(rng, state, weights)
		return one(m, app.ApplyAsyncMutation(state, m))
	}}
}

func runNotificationFuzzSession(t *testing.T, rng *rand.Rand, seed int64, steps int, template string, weights mutations.MutationWeights) {
	t.Helper()
	state := app.GenNotificationState(rng)
	fuzzSession{template: template, seed: seed, steps: steps, state: func() any { return state.ToMap() }, change: func() []mutations.Mutation {
		m := app.GenNotificationMutation(rng, state, weights)
		return one(m, app.ApplyNotificationMutation(state, m))
	}}.run(t)
}

func runBulkFuzzSession(t *testing.T, rng *rand.Rand, seed int64, steps int, template string, weights mutations.MutationWeights) {
	t.Helper()
	state := app.GenBulkState(rng)
	fuzzSession{template: template, seed: seed, steps: steps, state: func() any { return state.ToMap() }, change: func() []mutations.Mutation {
		m := app.GenBulkMutation(rng, state, weights)
		return one(m, app.ApplyBulkMutation(state, m))
	}}.run(t)
}
