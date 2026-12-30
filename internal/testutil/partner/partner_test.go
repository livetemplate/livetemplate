package partner

import "testing"

// ended notes how a test ends. The real Fatalf and Skipf do not return.
type ended struct {
	testing.TB
	first string
}

func (e *ended) Helper()               {}
func (e *ended) Fatalf(string, ...any) { e.note("error") }
func (e *ended) Skipf(string, ...any)  { e.note("skip") }
func (e *ended) note(how string) {
	if e.first == "" {
		e.first = how
	}
}

func TestMissing(t *testing.T) {
	for _, test := range []struct{ ci, required, want string }{
		{"", "", "skip"},
		{"true", "", "error"},
		{"", "1", "error"},
	} {
		t.Setenv("CI", test.ci)
		t.Setenv("LIVETEMPLATE_ORACLE_REQUIRED", test.required)
		e := &ended{TB: t}
		Missing(e, "a client")
		if e.first != test.want {
			t.Errorf("CI=%q, required=%q: %s, want %s", test.ci, test.required, e.first, test.want)
		}
	}
}
