package livetemplate

import (
	"os"
	"strings"
	"testing"
	"time"
)

// clearLVTEnv blanks every LVT_* variable for the test, so a developer's
// shell or CI settings can't leak in. LoadEnvConfig treats "" as unset.
func clearLVTEnv(t *testing.T) {
	t.Helper()
	for _, kv := range os.Environ() {
		if k, _, _ := strings.Cut(kv, "="); strings.HasPrefix(k, "LVT_") {
			t.Setenv(k, "")
		}
	}
}

func TestNew_ReadsEnvConfig(t *testing.T) {
	t.Run("no variables set changes nothing", func(t *testing.T) {
		clearLVTEnv(t)
		opts, err := envOptions()
		if err != nil {
			t.Fatal(err)
		}
		if len(opts) != 0 {
			t.Errorf("envOptions() returned %d options with no LVT_* set, want 0", len(opts))
		}
		tmpl, err := New("test")
		if err != nil {
			t.Fatal(err)
		}
		if tmpl.config.DevMode || tmpl.config.ShutdownTimeout != 0 {
			t.Errorf("DevMode = %v, ShutdownTimeout = %s; want false, 0", tmpl.config.DevMode, tmpl.config.ShutdownTimeout)
		}
	})

	t.Run("LVT_DEV_MODE applies with no options", func(t *testing.T) {
		clearLVTEnv(t)
		t.Setenv("LVT_DEV_MODE", "true")
		tmpl, err := New("test")
		if err != nil {
			t.Fatal(err)
		}
		if !tmpl.config.DevMode {
			t.Error("DevMode = false, want true from LVT_DEV_MODE")
		}
	})

	t.Run("an option in code wins", func(t *testing.T) {
		clearLVTEnv(t)
		t.Setenv("LVT_DEV_MODE", "true")
		tmpl, err := New("test", WithDevMode(false))
		if err != nil {
			t.Fatal(err)
		}
		if tmpl.config.DevMode {
			t.Error("DevMode = true, want false from WithDevMode(false)")
		}
	})

	t.Run("LVT_SHUTDOWN_TIMEOUT applies only when set", func(t *testing.T) {
		clearLVTEnv(t)
		t.Setenv("LVT_SHUTDOWN_TIMEOUT", "5s")
		tmpl, err := New("test")
		if err != nil {
			t.Fatal(err)
		}
		if tmpl.config.ShutdownTimeout != 5*time.Second {
			t.Errorf("ShutdownTimeout = %s, want 5s", tmpl.config.ShutdownTimeout)
		}
	})

	t.Run("an invalid value is an error", func(t *testing.T) {
		clearLVTEnv(t)
		t.Setenv("LVT_DEV_MODE", "maybe")
		if _, err := New("test"); err == nil || !strings.Contains(err.Error(), "LVT_DEV_MODE") {
			t.Errorf("New error = %v, want one naming LVT_DEV_MODE", err)
		}
	})
}
