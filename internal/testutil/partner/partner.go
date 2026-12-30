// Package partner is for tests that need something from outside this
// repository: the client, or Docker.
package partner

import (
	"os"
	"testing"
)

// Required says that a missing partner is an error. This is so in CI, where a
// skip hides that nobody ran the test. scripts/check-pair.sh sets
// LIVETEMPLATE_ORACLE_REQUIRED for the same on a developer's computer.
func Required() bool {
	return os.Getenv("CI") != "" || os.Getenv("LIVETEMPLATE_ORACLE_REQUIRED") == "1"
}

// Missing ends the test, because it needs the partner what: with an error if
// partners are required, and else with a skip.
func Missing(t testing.TB, what string) {
	t.Helper()
	if Required() {
		t.Fatalf("this test needs %s, and in CI a missing partner is an error", what)
	}
	t.Skipf("SKIPPED, not tested: this test needs %s", what)
}
