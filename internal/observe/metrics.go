package observe

import (
	"log/slog"
	"slices"
	"sync/atomic"
	"time"
)

// Metrics tracks operational metrics using slog for emission.
// All metrics are thread-safe using atomic operations.
//
// The recording methods the render and dispatch paths call are safe on a nil
// *Metrics, so a handler with metrics disabled records nothing and pays nothing.
type Metrics struct {
	logger *slog.Logger

	// Counters (atomic for thread safety)
	actionsProcessed  atomic.Int64
	templatesExecuted atomic.Int64
	treesBuilt        atomic.Int64
	treesDiffed       atomic.Int64
	publishesSent     atomic.Int64
	errorsEncountered atomic.Int64

	// WebSocket async sending counters
	wsBufferFull       atomic.Int64 // Total count of buffer overflow events
	wsSlowClientCloses atomic.Int64 // Total count of connections closed due to slow clients
	wsWriteErrors      atomic.Int64 // Total count of WebSocket write errors
	wsDispatchDropped  atomic.Int64 // Total count of publish dispatch drops (channel full)

	// Wire format metrics (fingerprint-based diff tracking)
	fullTreeSends         atomic.Int64 // Total sends with statics (structure changed or first render)
	dynamicsOnlySends     atomic.Int64 // Total sends without statics (structure unchanged)
	fingerprintMismatches atomic.Int64 // Total fingerprint mismatches (structure changes detected)

	// Gauges (atomic for thread safety)
	activeConnections atomic.Int64
	activeGroups      atomic.Int64

	// WebSocket async sending gauges
	wsSendBufferSize atomic.Int64 // Current total messages queued across all connections

	// Histograms (track duration distributions)
	templateDurations *DurationHistogram
	buildDurations    *DurationHistogram
	diffDurations     *DurationHistogram
	actionDurations   *DurationHistogram

	// Wire format histogram (track payload sizes)
	updatePayloadBytes *SizeHistogram
}

// NewMetrics creates a new metrics tracker.
func NewMetrics(logger *slog.Logger) *Metrics {
	return &Metrics{
		logger:             logger,
		templateDurations:  NewDurationHistogram(),
		buildDurations:     NewDurationHistogram(),
		diffDurations:      NewDurationHistogram(),
		actionDurations:    NewDurationHistogram(),
		updatePayloadBytes: NewSizeHistogram(),
	}
}

// Counter operations

// Now returns the current time, or the zero time on a nil *Metrics so a
// disabled recorder skips the clock read.
func (m *Metrics) Now() time.Time {
	if m == nil {
		return time.Time{}
	}
	return time.Now()
}

// ActionProcessed records one dispatched action and how long it took.
func (m *Metrics) ActionProcessed(duration time.Duration) {
	if m == nil {
		return
	}
	m.actionsProcessed.Add(1)
	m.actionDurations.Record(duration)
}

// TemplateExecuted records template execution.
func (m *Metrics) TemplateExecuted(duration time.Duration) {
	if m == nil {
		return
	}
	m.templatesExecuted.Add(1)
	m.templateDurations.Record(duration)
}

// TreeBuilt records tree building.
func (m *Metrics) TreeBuilt(duration time.Duration) {
	if m == nil {
		return
	}
	m.treesBuilt.Add(1)
	m.buildDurations.Record(duration)
}

// TreeDiffed records tree diffing.
func (m *Metrics) TreeDiffed(duration time.Duration) {
	if m == nil {
		return
	}
	m.treesDiffed.Add(1)
	m.diffDurations.Record(duration)
}

// PublishSent increments the publishes-sent counter. It is called once per
// receiving connection each time a peer-fan-out dispatch is enqueued —
// covering ctx.Publish, Session.TriggerAction, and cross-instance group/topic
// re-fan-out.
func (m *Metrics) PublishSent() {
	m.publishesSent.Add(1)
}

// ErrorEncountered increments the errors counter.
func (m *Metrics) ErrorEncountered() {
	if m == nil {
		return
	}
	m.errorsEncountered.Add(1)
}

// Gauge operations

// ConnectionAdded increments active connections.
func (m *Metrics) ConnectionAdded() {
	m.activeConnections.Add(1)
}

// ConnectionRemoved decrements active connections.
func (m *Metrics) ConnectionRemoved() {
	m.activeConnections.Add(-1)
}

// GroupCreated increments active groups.
func (m *Metrics) GroupCreated() {
	m.activeGroups.Add(1)
}

// GroupRemoved decrements active groups.
func (m *Metrics) GroupRemoved() {
	m.activeGroups.Add(-1)
}

// WebSocket async sending operations

// WSBufferFull increments the buffer overflow counter.
func (m *Metrics) WSBufferFull() {
	m.wsBufferFull.Add(1)
}

// WSSlowClientClose increments the slow client close counter.
func (m *Metrics) WSSlowClientClose() {
	m.wsSlowClientCloses.Add(1)
}

// WSWriteError increments the write error counter.
func (m *Metrics) WSWriteError() {
	m.wsWriteErrors.Add(1)
}

// WSSetBufferSize sets the current total buffer size across all connections.
func (m *Metrics) WSSetBufferSize(size int64) {
	m.wsSendBufferSize.Store(size)
}

// WSAddBufferSize adds to the current buffer size (when message queued).
func (m *Metrics) WSAddBufferSize(delta int64) {
	m.wsSendBufferSize.Add(delta)
}

// WSDispatchDropped increments the publish dispatch drop counter.
func (m *Metrics) WSDispatchDropped() {
	m.wsDispatchDropped.Add(1)
}

// Wire format metrics operations

// FullTreeSent records when a full tree (with statics) is sent to the client.
// This happens on first render or when the structure fingerprint changes.
func (m *Metrics) FullTreeSent() {
	if m == nil {
		return
	}
	m.fullTreeSends.Add(1)
}

// DynamicsOnlySent records when only dynamics (no statics) are sent.
// This happens when structure is unchanged (fingerprints match).
func (m *Metrics) DynamicsOnlySent() {
	if m == nil {
		return
	}
	m.dynamicsOnlySends.Add(1)
}

// FingerprintMismatch records when a structure change is detected via fingerprint comparison.
func (m *Metrics) FingerprintMismatch() {
	if m == nil {
		return
	}
	m.fingerprintMismatches.Add(1)
}

// UpdatePayloadSent records the size of an update payload sent to the client.
func (m *Metrics) UpdatePayloadSent(sizeBytes int) {
	if m == nil {
		return
	}
	m.updatePayloadBytes.Record(int64(sizeBytes))
}

// EmitPeriodically emits metrics at the specified interval.
// This should be called in a goroutine: go metrics.EmitPeriodically(60*time.Second)
func (m *Metrics) EmitPeriodically(interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for range ticker.C {
		m.emit()
	}
}

// emit logs current metric values via slog.
func (m *Metrics) emit() {
	m.logger.Info("metrics",
		// Counters
		"actions_processed", m.actionsProcessed.Load(),
		"templates_executed", m.templatesExecuted.Load(),
		"trees_built", m.treesBuilt.Load(),
		"trees_diffed", m.treesDiffed.Load(),
		"publishes_sent", m.publishesSent.Load(),
		"errors_encountered", m.errorsEncountered.Load(),

		// WebSocket async sending counters
		"ws_buffer_full", m.wsBufferFull.Load(),
		"ws_slow_client_closes", m.wsSlowClientCloses.Load(),
		"ws_write_errors", m.wsWriteErrors.Load(),

		// Wire format counters (fingerprint-based diff tracking)
		"full_tree_sends", m.fullTreeSends.Load(),
		"dynamics_only_sends", m.dynamicsOnlySends.Load(),
		"fingerprint_mismatches", m.fingerprintMismatches.Load(),

		// Gauges
		"active_connections", m.activeConnections.Load(),
		"active_groups", m.activeGroups.Load(),
		"ws_send_buffer_size", m.wsSendBufferSize.Load(),

		// Histogram percentiles (template execution)
		"template_p50_ms", m.templateDurations.Percentile(50),
		"template_p95_ms", m.templateDurations.Percentile(95),
		"template_p99_ms", m.templateDurations.Percentile(99),

		// Histogram percentiles (tree building)
		"build_p50_ms", m.buildDurations.Percentile(50),
		"build_p95_ms", m.buildDurations.Percentile(95),

		// Histogram percentiles (tree diffing)
		"diff_p50_ms", m.diffDurations.Percentile(50),
		"diff_p95_ms", m.diffDurations.Percentile(95),

		// Histogram percentiles (action processing)
		"action_p50_ms", m.actionDurations.Percentile(50),
		"action_p95_ms", m.actionDurations.Percentile(95),

		// Histogram percentiles (update payload sizes)
		"payload_p50_bytes", m.updatePayloadBytes.Percentile(50),
		"payload_p95_bytes", m.updatePayloadBytes.Percentile(95),
		"payload_p99_bytes", m.updatePayloadBytes.Percentile(99),
	)
}

// sampleRing keeps the last ringSize samples plus a running count and sum.
// Record is lock-free: three atomic operations and no allocation.
type sampleRing struct {
	samples [ringSize]atomic.Int64
	count   atomic.Int64
	sum     atomic.Int64
}

const ringSize = 1000

func (r *sampleRing) record(v int64) {
	n := r.count.Add(1)
	r.samples[(n-1)%ringSize].Store(v)
	r.sum.Add(v)
}

// percentile returns the approximate p-th percentile (0-100) of the retained
// samples, or 0 when there are none.
func (r *sampleRing) percentile(p int) int64 {
	if p < 0 || p > 100 {
		return 0
	}
	n := int(min(r.count.Load(), ringSize))
	if n == 0 {
		return 0
	}
	sorted := make([]int64, n)
	for i := range sorted {
		sorted[i] = r.samples[i].Load()
	}
	slices.Sort(sorted)
	return sorted[min(p*n/100, n-1)]
}

// DurationHistogram tracks the distribution of the last 1000 durations.
// Thread-safe.
type DurationHistogram struct {
	ring sampleRing
}

// NewDurationHistogram creates a new duration histogram.
func NewDurationHistogram() *DurationHistogram {
	return &DurationHistogram{}
}

// Record adds a duration sample to the histogram.
func (h *DurationHistogram) Record(d time.Duration) {
	h.ring.record(int64(d))
}

// Percentile returns the approximate percentile value in milliseconds.
// p should be between 0 and 100 (e.g., 50 for median, 95 for p95).
func (h *DurationHistogram) Percentile(p int) int64 {
	return h.PercentileDuration(p).Milliseconds()
}

// PercentileDuration returns the approximate percentile value at full resolution.
func (h *DurationHistogram) PercentileDuration(p int) time.Duration {
	return time.Duration(h.ring.percentile(p))
}

// Count returns how many samples have been recorded in total.
func (h *DurationHistogram) Count() int64 {
	return h.ring.count.Load()
}

// Sum returns the total of all recorded durations.
func (h *DurationHistogram) Sum() time.Duration {
	return time.Duration(h.ring.sum.Load())
}

// SizeHistogram tracks the distribution of the last 1000 byte sizes.
// Thread-safe.
type SizeHistogram struct {
	ring sampleRing
}

// NewSizeHistogram creates a new size histogram.
func NewSizeHistogram() *SizeHistogram {
	return &SizeHistogram{}
}

// Record adds a size sample (in bytes) to the histogram.
func (h *SizeHistogram) Record(sizeBytes int64) {
	h.ring.record(sizeBytes)
}

// Percentile returns the approximate percentile value in bytes.
// p should be between 0 and 100 (e.g., 50 for median, 95 for p95).
func (h *SizeHistogram) Percentile(p int) int64 {
	return h.ring.percentile(p)
}

// Count returns how many samples have been recorded in total.
func (h *SizeHistogram) Count() int64 {
	return h.ring.count.Load()
}

// Sum returns the total of all recorded sizes in bytes.
func (h *SizeHistogram) Sum() int64 {
	return h.ring.sum.Load()
}
