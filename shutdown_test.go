package livetemplate

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// ShutdownState is a test state for shutdown tests
type ShutdownState struct {
	Title, Name string
	Value       int
}

// ShutdownController is a test controller for shutdown tests
type ShutdownController struct{}

func TestLiveHandler_Shutdown_RejectsNewConnections(t *testing.T) {
	tmpl := Must(New("shutdown-test"))
	handler := tmpl.Handle(&ShutdownController{}, AsState(&ShutdownState{}))

	// Start shutdown
	ctx, cancel := context.WithTimeout(context.Background(), 1*time.Second)
	defer cancel()

	go func() {
		_ = handler.Shutdown(ctx)
	}()

	// Give shutdown a moment to start
	time.Sleep(50 * time.Millisecond)

	// Try to get the concrete handler to check shutdown state
	lh, ok := handler.(*liveHandler)
	if !ok {
		t.Fatal("Handler is not *liveHandler")
	}

	// Verify shutdown flag is set
	if !lh.isShutdown.Load() {
		t.Error("Expected isShutdown to be true after Shutdown() called")
	}
}

func TestLiveHandler_Shutdown_Idempotent(t *testing.T) {
	tmpl := Must(New("shutdown-idempotent-test"))
	handler := tmpl.Handle(&ShutdownController{}, AsState(&ShutdownState{}))

	lh, ok := handler.(*liveHandler)
	if !ok {
		t.Fatal("Handler is not *liveHandler")
	}

	ctx := context.Background()

	// Call Shutdown multiple times
	var wg sync.WaitGroup
	errors := make(chan error, 3)

	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errors <- lh.Shutdown(ctx)
		}()
	}

	wg.Wait()
	close(errors)

	// All calls should complete without error
	for err := range errors {
		if err != nil {
			t.Errorf("Shutdown returned error: %v", err)
		}
	}
}

func TestLiveHandler_Shutdown_WaitsForConnections(t *testing.T) {
	tmpl := Must(New("shutdown-wait-test"))
	handler := tmpl.Handle(&ShutdownController{}, AsState(&ShutdownState{}))

	lh, ok := handler.(*liveHandler)
	if !ok {
		t.Fatal("Handler is not *liveHandler")
	}

	// Simulate active connections by incrementing WaitGroup
	lh.shutdownWg.Add(2)

	// Start shutdown in background
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	done := make(chan error)
	go func() {
		done <- lh.Shutdown(ctx)
	}()

	// Give shutdown a moment to start
	time.Sleep(50 * time.Millisecond)

	// Shutdown should still be waiting
	select {
	case <-done:
		t.Error("Shutdown completed too early, should be waiting for connections")
	default:
		// Good, still waiting
	}

	// Release one connection
	lh.shutdownWg.Done()
	time.Sleep(50 * time.Millisecond)

	// Should still be waiting
	select {
	case <-done:
		t.Error("Shutdown completed too early, should be waiting for remaining connection")
	default:
		// Good, still waiting
	}

	// Release second connection
	lh.shutdownWg.Done()

	// Now shutdown should complete
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Shutdown returned error: %v", err)
		}
	case <-time.After(200 * time.Millisecond):
		t.Error("Shutdown did not complete after all connections released")
	}
}

func TestLiveHandler_Shutdown_TimeoutForce(t *testing.T) {
	tmpl := Must(New("shutdown-timeout-test"))
	handler := tmpl.Handle(&ShutdownController{}, AsState(&ShutdownState{}))

	lh, ok := handler.(*liveHandler)
	if !ok {
		t.Fatal("Handler is not *liveHandler")
	}

	// Simulate a connection that won't close
	lh.shutdownWg.Add(1)

	// Start shutdown with short timeout
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	start := time.Now()
	err := lh.Shutdown(ctx)
	elapsed := time.Since(start)

	// Should timeout
	if err == nil {
		t.Error("Expected timeout error, got nil")
	}

	if err != context.DeadlineExceeded {
		t.Errorf("Expected DeadlineExceeded error, got %v", err)
	}

	// Should timeout after approximately 100ms
	if elapsed < 90*time.Millisecond || elapsed > 200*time.Millisecond {
		t.Errorf("Shutdown took %v, expected ~100ms", elapsed)
	}

	// Clean up - don't leave the WaitGroup hanging
	lh.shutdownWg.Done()
}

func TestLiveHandler_Shutdown_EmptyHandler(t *testing.T) {
	tmpl := Must(New("shutdown-empty-test"))
	handler := tmpl.Handle(&ShutdownController{}, AsState(&ShutdownState{}))

	// Shutdown with no connections should complete immediately
	ctx, cancel := context.WithTimeout(context.Background(), 1*time.Second)
	defer cancel()

	start := time.Now()
	err := handler.Shutdown(ctx)
	elapsed := time.Since(start)

	if err != nil {
		t.Errorf("Shutdown returned error: %v", err)
	}

	// Should complete very quickly (< 100ms)
	if elapsed > 100*time.Millisecond {
		t.Errorf("Empty shutdown took too long: %v", elapsed)
	}
}

// TestLiveHandler_Shutdown_TimeoutOption covers #573: WithShutdownTimeout bounds
// the wait even when the caller's context never expires.
func TestLiveHandler_Shutdown_TimeoutOption(t *testing.T) {
	tmpl := Must(New("shutdown-timeout-option", WithShutdownTimeout(50*time.Millisecond)))
	lh := tmpl.Handle(&ShutdownController{}, AsState(&ShutdownState{})).(*liveHandler)

	// Stand in for a connection that never finishes.
	lh.shutdownWg.Add(1)
	defer lh.shutdownWg.Done()

	done := make(chan error, 1)
	go func() { done <- lh.Shutdown(context.Background()) }()

	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Shutdown error = %v, want context.DeadlineExceeded", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Shutdown ignored WithShutdownTimeout and kept waiting")
	}
}

// An earlier deadline on the caller's context still wins over the option.
func TestLiveHandler_Shutdown_ContextDeadlineWins(t *testing.T) {
	tmpl := Must(New("shutdown-ctx-wins", WithShutdownTimeout(time.Hour)))
	lh := tmpl.Handle(&ShutdownController{}, AsState(&ShutdownState{})).(*liveHandler)

	lh.shutdownWg.Add(1)
	defer lh.shutdownWg.Done()

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	done := make(chan error, 1)
	go func() { done <- lh.Shutdown(ctx) }()

	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Shutdown error = %v, want context.DeadlineExceeded", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Shutdown waited past the caller's deadline")
	}
}

// slowOpening is an app that waits at one step while a WebSocket opens.
type slowOpening struct {
	AnonymousAuthenticator
	*GorillaUpgrader
	at      string
	arrived chan struct{}
	goOn    chan struct{}
}

func (o *slowOpening) wait(at string) {
	if o.at == at {
		o.arrived <- struct{}{}
		<-o.goOn
	}
}

func (o *slowOpening) Identify(*http.Request) (string, error) {
	o.wait("Identify")
	return "", nil
}

func (o *slowOpening) Upgrade(w http.ResponseWriter, r *http.Request, header http.Header) (WSConn, error) {
	o.wait("before the handshake")
	conn, err := o.GorillaUpgrader.Upgrade(w, r, header)
	o.wait("after the handshake")
	return conn, err
}

func (o *slowOpening) Mount(s ShutdownState, _ *Context) (ShutdownState, error) {
	o.wait("Mount")
	return s, nil
}

func (o *slowOpening) serve(t *testing.T) (h *liveHandler, wsURL string) {
	h = Must(New("shutdown-open", WithParseText(`<p>{{.Title}}</p>`), WithAuthenticator(o), WithUpgrader(o))).
		Handle(o, AsState(&ShutdownState{})).(*liveHandler)
	server := httptest.NewServer(h)
	t.Cleanup(server.Close)
	return h, "ws" + strings.TrimPrefix(server.URL, "http")
}

// openUntilClosed opens a WebSocket and returns the error that ends it.
func openUntilClosed(wsURL string) error {
	ws, resp, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusServiceUnavailable {
			return errRefused
		}
		return err
	}
	defer func() { _ = ws.Close() }()
	_ = ws.SetReadDeadline(time.Now().Add(10 * time.Second))
	for {
		if _, _, err := ws.ReadMessage(); err != nil {
			return err
		}
	}
}

var errRefused = errors.New("status 503")

func TestShutdownDuringOpen(t *testing.T) {
	for _, at := range []string{"Identify", "before the handshake", "after the handshake", "Mount"} {
		t.Run(at, func(t *testing.T) {
			app := &slowOpening{GorillaUpgrader: NewGorillaUpgrader(), at: at, arrived: make(chan struct{}), goOn: make(chan struct{})}
			h, wsURL := app.serve(t)
			ended := make(chan error, 1)
			go func() { ended <- openUntilClosed(wsURL) }()
			<-app.arrived

			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			down := make(chan error, 1)
			go func() { down <- h.Shutdown(ctx) }()
			for !h.isShutdown.Load() {
				time.Sleep(time.Millisecond)
			}
			select {
			case err := <-down:
				t.Fatalf("Shutdown did not wait for the WebSocket that opens: %v", err)
			case <-time.After(20 * time.Millisecond):
			}
			close(app.goOn)

			if err := <-down; err != nil {
				t.Errorf("Shutdown: %v", err)
			}
			if err := <-ended; !websocket.IsCloseError(err, websocket.CloseGoingAway) {
				t.Errorf("the browser got %v, want the close message of Shutdown", err)
			}
			if err := openUntilClosed(wsURL); err != errRefused {
				t.Errorf("a WebSocket after Shutdown got %v, want %v", err, errRefused)
			}
		})
	}

	t.Run("many at the same moment", func(t *testing.T) {
		h, wsURL := (&slowOpening{GorillaUpgrader: NewGorillaUpgrader()}).serve(t)
		const browsers = 30
		ended := make(chan error, browsers)
		for range browsers {
			go func() { ended <- openUntilClosed(wsURL) }()
		}
		for h.registry.Count() == 0 {
			time.Sleep(100 * time.Microsecond)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		if err := h.Shutdown(ctx); err != nil {
			t.Errorf("Shutdown: %v", err)
		}
		if n := h.registry.Count(); n != 0 {
			t.Errorf("%d connections are open after Shutdown", n)
		}
		for range browsers {
			if err := <-ended; err != errRefused && !websocket.IsCloseError(err, websocket.CloseGoingAway) {
				t.Errorf("a browser got %v, want the close message or %v", err, errRefused)
			}
		}
	})
}
