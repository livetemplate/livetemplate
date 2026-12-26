package livetemplate

import (
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/livetemplate/livetemplate/inspect"
)

// TestRulesOfEachCause runs each line of TestEachCause with WithInspect, and compares the
// rules in the record with the ones that the line names. A ping and a message that core
// refuses before it reads it have no record.
func TestRulesOfEachCause(t *testing.T) {
	t.Chdir(t.TempDir()) // for .uploads
	for _, c := range eachCause() {
		if c.rule == "" || strings.HasPrefix(c.rule, "m1") || strings.HasPrefix(c.rule, "m2") {
			continue
		}
		t.Run(strings.ReplaceAll(c.rule+" "+c.name+" over "+c.over, " ", "_"), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rec := inspect.NewRecorder(inspect.Info{}, nil)
				var first, last, page uint64
				do := c.do
				c.opts = append(slices.Clone(c.opts), WithInspect(rec))
				c.do = func(b *causeBrowser) {
					if c.over == "socket" || c.over == onItsSocket {
						page = lastConnection.Load()
					}
					first = rec.NextID()
					do(b)
					time.Sleep(10 * time.Second) // of the bubble, as in observe
					synctest.Wait()
					last = rec.NextID()
				}
				c.observe(t)
				got := ""
				for _, r := range rec.Records() {
					if got == "" && first < r.ID && r.ID < last && r.Connection == page {
						got = strings.Join(append(ruleAt(r, "action", "m", "Page"), ruleAt(r, "action", "r", "Page")...), " ")
					}
				}
				updated := slices.ContainsFunc(c.want.this, func(line string) bool {
					return strings.HasPrefix(line, "reply to") || strings.HasPrefix(line, "push")
				})
				want := c.rule
				if strings.HasPrefix(c.name, "guard at the start of an upload") { // it runs no method
					want = "m5"
				}
				if got != want && (updated || got != "") {
					t.Errorf("the record has the rules %q, want %q", got, want)
				}
			})
		})
	}
}
