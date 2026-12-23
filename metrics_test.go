package livetemplate

import (
	"errors"
	"github.com/livetemplate/livetemplate/internal/testutil"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// MetricsTestState is a simple test state
type MetricsTestState struct {
	Title, Name string
	Value       int
}

// MetricsTestController is an empty controller for metrics tests
type MetricsTestController struct{}

func TestLiveHandler_MetricsHandler(t *testing.T) {
	tmpl := Must(New("metrics-handler-test"))
	handler := tmpl.Handle(&MetricsTestController{}, AsState(&MetricsTestState{}))

	metricsHandler := handler.MetricsHandler()

	// Test GET request
	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	rec := httptest.NewRecorder()

	metricsHandler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("Expected status 200, got %d", rec.Code)
	}

	contentType := rec.Header().Get("Content-Type")
	if !strings.Contains(contentType, "text/plain") {
		t.Errorf("Expected content-type text/plain, got %s", contentType)
	}

	body := rec.Body.String()

	// Verify key metrics are present
	requiredMetrics := []string{
		"livetemplate_connections_active",
		"livetemplate_actions_processed_total",
		"livetemplate_templates_executed_total",
	}

	for _, metric := range requiredMetrics {
		if !strings.Contains(body, metric) {
			t.Errorf("Metrics output missing: %s", metric)
		}
	}

	// Verify Prometheus format
	if !strings.Contains(body, "# HELP") {
		t.Error("Metrics should include HELP directives")
	}

	if !strings.Contains(body, "# TYPE") {
		t.Error("Metrics should include TYPE directives")
	}
}

func TestLiveHandler_MetricsHandler_MethodNotAllowed(t *testing.T) {
	tmpl := Must(New("metrics-method-test"))
	handler := tmpl.Handle(&MetricsTestController{}, AsState(&MetricsTestState{}))

	metricsHandler := handler.MetricsHandler()

	// Test POST request (should be rejected)
	req := httptest.NewRequest(http.MethodPost, "/metrics", nil)
	rec := httptest.NewRecorder()

	metricsHandler.ServeHTTP(rec, req)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("Expected status 405, got %d", rec.Code)
	}
}

func TestLiveHandler_MetricsHandler_Format(t *testing.T) {
	tmpl := Must(New("metrics-format-test"))
	handler := tmpl.Handle(&MetricsTestController{}, AsState(&MetricsTestState{}))

	metricsHandler := handler.MetricsHandler()

	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	rec := httptest.NewRecorder()

	metricsHandler.ServeHTTP(rec, req)

	body := rec.Body.String()
	lines := strings.Split(body, "\n")

	// Check format of each line
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		// Should be either a comment or a metric line
		if strings.HasPrefix(line, "#") {
			// Comment line - should be HELP or TYPE
			if !strings.HasPrefix(line, "# HELP") && !strings.HasPrefix(line, "# TYPE") {
				t.Errorf("Invalid comment line: %s", line)
			}
		} else {
			// Metric line - should have format: metric_name{labels} value
			// or metric_name value
			parts := strings.Fields(line)
			if len(parts) < 2 {
				t.Errorf("Invalid metric line (missing value): %s", line)
			}

			// Metric name should start with livetemplate_
			metricName := strings.Split(parts[0], "{")[0]
			if !strings.HasPrefix(metricName, "livetemplate_") {
				t.Errorf("Metric name should have livetemplate_ prefix: %s", metricName)
			}
		}
	}
}

type liveMetricsState struct {
	Count  int
	Big    bool
	Broken bool
	None   []int
}

type liveMetricsController struct{}

// Break gives a state that the template cannot show.
func (c *liveMetricsController) Break(state liveMetricsState, _ *Context) (liveMetricsState, error) {
	state.Broken = !state.Broken
	return state, nil
}

func (c *liveMetricsController) Inc(state liveMetricsState, _ *Context) (liveMetricsState, error) {
	state.Count++
	return state, nil
}

func (c *liveMetricsController) Toggle(state liveMetricsState, _ *Context) (liveMetricsState, error) {
	state.Big = !state.Big
	return state, nil
}

func (c *liveMetricsController) Fail(state liveMetricsState, _ *Context) (liveMetricsState, error) {
	return state, errors.New("boom")
}

func (c *liveMetricsController) Validate(state liveMetricsState, _ *Context) (liveMetricsState, error) {
	return state, FieldError{Field: "name", Message: "required"}
}

func scrapeMetrics(t *testing.T, handler LiveHandler) map[string]float64 {
	t.Helper()
	rec := httptest.NewRecorder()
	handler.MetricsHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("metrics status = %d, want 200", rec.Code)
	}
	return testutil.ParsePrometheusMetrics(rec.Body.String())
}

// TestLiveHandler_MetricsMoveOnRealTraffic covers #577: every exported metric
// that names something on the connect, dispatch, render and send paths moves
// when a real WebSocket client drives those paths.
func TestLiveHandler_MetricsMoveOnRealTraffic(t *testing.T) {
	tmpl, err := New("live-metrics", WithAuthenticator(&fixedGroupAuth{groupID: t.Name()}))
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	if tmpl, err = tmpl.Parse(`<div>{{.Count}}</div>{{if .Big}}<p>big {{.Count}}</p>{{end}}{{if .Broken}}{{index .None 1}}{{end}}`); err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	handler := tmpl.Handle(&liveMetricsController{}, AsState(&liveMetricsState{}))
	server := httptest.NewServer(handler)
	defer server.Close()

	before := scrapeMetrics(t, handler)
	for name, v := range before {
		if v != 0 {
			t.Errorf("%s = %v before any traffic, want 0", name, v)
		}
	}

	ws := connectWS(t, "ws"+strings.TrimPrefix(server.URL, "http")+"/")
	for _, action := range []string{"Inc", "Toggle", "Fail", "Validate"} {
		sendWSAction(t, ws, action, nil)
		readWSUpdate(t, ws, 2*time.Second)
	}
	sendWSAction(t, ws, "Break", nil) // no message
	sendWSAction(t, ws, "Break", nil)
	readWSUpdate(t, ws, 2*time.Second)

	got := scrapeMetrics(t, handler)
	exactly := map[string]float64{
		"livetemplate_actions_processed_total":         6,
		"livetemplate_action_duration_seconds_count":   6,
		"livetemplate_templates_executed_total":        6, // the first message, and one for each action that the template can show
		"livetemplate_template_duration_seconds_count": 6,
		"livetemplate_trees_built_total":               6,
		"livetemplate_build_duration_seconds_count":    6,
		"livetemplate_trees_diffed_total":              5, // the first message has nothing to compare with
		"livetemplate_diff_duration_seconds_count":     5,
		"livetemplate_full_tree_sends_total":           2, // the first message and the {{if}}
		"livetemplate_dynamics_only_sends_total":       4,
		"livetemplate_fingerprint_mismatches_total":    1,
		"livetemplate_update_payload_bytes_count":      6,
		"livetemplate_connections_active":              1,
		"livetemplate_groups_active":                   1,
		"livetemplate_errors_total":                    2, // Fail and the template; not the FieldError of Validate
	}
	for name, want := range exactly {
		if got[name] != want {
			t.Errorf("%s = %v, want %v", name, got[name], want)
		}
	}

	if err := ws.Close(); err != nil {
		t.Logf("ws close: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		after := scrapeMetrics(t, handler)
		if after["livetemplate_connections_active"] == 0 && after["livetemplate_groups_active"] == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("gauges did not return to 0 after disconnect: connections=%v groups=%v",
				after["livetemplate_connections_active"], after["livetemplate_groups_active"])
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestLiveHandler_MetricsDisabled covers #573: with metrics off the handler
// still serves actions, records nothing and exposes no metrics endpoint.
func TestLiveHandler_MetricsDisabled(t *testing.T) {
	tmpl, err := New("metrics-disabled", WithMetricsDisabled(), WithAuthenticator(&fixedGroupAuth{groupID: t.Name()}))
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	if tmpl, err = tmpl.Parse(`<div>{{.Count}}</div>`); err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	handler := tmpl.Handle(&liveMetricsController{}, AsState(&liveMetricsState{}))
	server := httptest.NewServer(handler)
	defer server.Close()

	if lh := handler.(*liveHandler); lh.metrics != nil || tmpl.metrics.Load() != nil {
		t.Error("a metrics recorder exists although metrics are disabled")
	}

	rec := httptest.NewRecorder()
	handler.MetricsHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("metrics status = %d, want 404", rec.Code)
	}

	ws := connectWS(t, "ws"+strings.TrimPrefix(server.URL, "http")+"/")
	defer func() { _ = ws.Close() }()
	sendWSAction(t, ws, "Inc", nil)
	assertTreeSlot(t, "action with metrics disabled", readWSUpdate(t, ws, 2*time.Second), "0", "1")
}
