package invariants

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"github.com/livetemplate/livetemplate/internal/build"
)

// TypeScriptOracle uses the real TypeScript client to apply diffs.
// It maintains a persistent Node.js process for efficiency.
type TypeScriptOracle struct {
	clientDir string
	process   *exec.Cmd
	stdin     io.WriteCloser
	stdout    *bufio.Reader
	stderr    io.ReadCloser
	mu        sync.Mutex
	closed    bool
}

// TypeScriptOracleRequest is sent to the oracle server.
type TypeScriptOracleRequest struct {
	OldTree any `json:"oldTree"`
	Diff    any `json:"diff"`
}

// TypeScriptOracleResponse is received from the oracle server.
type TypeScriptOracleResponse struct {
	HTML string `json:"html"`
	Tree any    `json:"tree"`
}

// ErrOracleClosed is returned when trying to use a closed oracle.
var ErrOracleClosed = errors.New("TypeScript oracle is closed")

// NewTypeScriptOracle starts a persistent Node.js process running oracle-server.js.
// The clientDir should point to the directory containing oracle-server.js.
func NewTypeScriptOracle(clientDir string) (*TypeScriptOracle, error) {
	// Verify oracle-server.js exists
	serverPath := filepath.Join(clientDir, "oracle-server.js")
	if _, err := os.Stat(serverPath); err != nil {
		return nil, fmt.Errorf("oracle-server.js not found at %s: %w", serverPath, err)
	}

	// Verify dist/state/tree-renderer.js exists (oracle-server.js requires it)
	rendererPath := filepath.Join(clientDir, "dist", "state", "tree-renderer.js")
	if _, err := os.Stat(rendererPath); err != nil {
		return nil, fmt.Errorf("tree-renderer.js not found at %s (run 'npm run build' in client directory): %w", rendererPath, err)
	}

	cmd := exec.Command("node", "oracle-server.js")
	cmd.Dir = clientDir

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("creating stdin pipe: %w", err)
	}

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("creating stdout pipe: %w", err)
	}

	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, fmt.Errorf("creating stderr pipe: %w", err)
	}

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("starting oracle server: %w", err)
	}

	return &TypeScriptOracle{
		clientDir: clientDir,
		process:   cmd,
		stdin:     stdin,
		stdout:    bufio.NewReader(stdout),
		stderr:    stderr,
	}, nil
}

// ApplyDiff sends a request to the persistent Node.js process and returns the result.
// This is equivalent to calling ApplyDiff in the Go oracle but uses the real TypeScript client.
func (o *TypeScriptOracle) ApplyDiff(oldTree, diffTree *build.TreeNode) (*TypeScriptOracleResponse, error) {
	return o.ApplyDiffRaw(TreeToMap(oldTree), TreeToMap(diffTree))
}

// ApplyDiffRaw sends raw map data to the oracle (for cases where trees are already converted).
func (o *TypeScriptOracle) ApplyDiffRaw(oldTree, diffTree map[string]any) (*TypeScriptOracleResponse, error) {
	var response TypeScriptOracleResponse
	if err := o.request(TypeScriptOracleRequest{OldTree: oldTree, Diff: diffTree}, &response); err != nil {
		return nil, err
	}
	return &response, nil
}

// Session is the whole client with one page.
type Session struct {
	o  *TypeScriptOracle
	id int
}

// SessionResult is what the client did with a message.
type SessionResult struct {
	Page     string   `json:"page"`     // the HTML of the page
	HTML     string   `json:"html"`     // the HTML that the client rebuilds from its tree
	Want     string   `json:"want"`     // the expected HTML, from the same parser
	InPlace  int      `json:"inPlace"`  // the lists of which Render wrote only the rows that changed, or -1 when the client then compared the page with all rows
	Warnings []string `json:"warnings"` // what the client logged
	Errors   []string `json:"errors"`
}

// ErrNoSession says that the client is too old for a session.
var ErrNoSession = errors.New("the client's oracle-server.js has no session: it needs a client after v0.39.8")

// OpenSession opens a page with this HTML in the live part.
func (o *TypeScriptOracle) OpenSession(html string) (*Session, error) {
	if _, err := os.Stat(filepath.Join(o.clientDir, "oracle-session.js")); err != nil {
		return nil, ErrNoSession
	}
	var response struct{ Session int }
	err := o.request(map[string]any{"open": html}, &response)
	return &Session{o, response.Session}, err
}

// Apply gives the client a message of the server.
func (s *Session) Apply(message json.RawMessage, want string) (*SessionResult, error) {
	var result SessionResult
	err := s.o.request(map[string]any{"session": s.id, "message": message, "want": want}, &result)
	return &result, err
}

// Close removes the page.
func (s *Session) Close() error {
	return s.o.request(map[string]any{"session": s.id, "close": true}, &struct{}{})
}

// request sends one JSON line to the Node.js process, and reads one.
func (o *TypeScriptOracle) request(request, response any) error {
	o.mu.Lock()
	defer o.mu.Unlock()

	if o.closed {
		return ErrOracleClosed
	}
	requestBytes, err := json.Marshal(request)
	if err != nil {
		return fmt.Errorf("marshaling request: %w", err)
	}
	if _, err := o.stdin.Write(append(requestBytes, '\n')); err != nil {
		return fmt.Errorf("writing request: %w", err)
	}

	type answer struct {
		line []byte
		err  error
	}
	answers := make(chan answer, 1)
	go func() {
		line, err := o.stdout.ReadBytes('\n')
		answers <- answer{line, err}
	}()

	select {
	case a := <-answers:
		if a.err != nil {
			// Try to read stderr for more context
			stderrBytes := make([]byte, 4096)
			n, _ := o.stderr.Read(stderrBytes)
			return fmt.Errorf("reading response: %w (stderr: %s)", a.err, stderrBytes[:n])
		}
		var failed struct{ Error string }
		if err := json.Unmarshal(a.line, &failed); err != nil {
			return fmt.Errorf("parsing response: %w (raw: %s)", err, a.line)
		}
		if failed.Error != "" {
			return fmt.Errorf("TypeScript oracle error: %s", failed.Error)
		}
		return json.Unmarshal(a.line, response)
	case <-time.After(10 * time.Second):
		// The goroutine still waits for this answer, and would take the next one.
		o.closed = true
		_ = o.process.Process.Kill()
		_ = o.process.Wait()
		return errors.New("timeout waiting for oracle response, so the oracle is stopped")
	}
}

// Close shuts down the oracle server process.
func (o *TypeScriptOracle) Close() error {
	o.mu.Lock()
	defer o.mu.Unlock()

	if o.closed {
		return nil
	}

	o.closed = true

	// Close stdin to signal server to exit
	if o.stdin != nil {
		if err := o.stdin.Close(); err != nil {
			return fmt.Errorf("closing stdin: %w", err)
		}
	}

	// Wait for process to exit with timeout
	done := make(chan error, 1)
	go func() {
		done <- o.process.Wait()
	}()

	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		// Force kill if it doesn't exit
		if err := o.process.Process.Kill(); err != nil {
			return fmt.Errorf("oracle server did not exit cleanly, kill failed: %w", err)
		}
		return errors.New("oracle server did not exit cleanly, killed")
	}
}

// OracleRequired says that a test must fail, and not skip, without a client.
// scripts/check-pair.sh sets it.
func OracleRequired() bool { return os.Getenv("LIVETEMPLATE_ORACLE_REQUIRED") == "1" }

// FindClientDir locates the TypeScript client directory containing oracle-server.js.
// When LIVETEMPLATE_CLIENT_DIR is set, it looks only there, so that a wrong
// path does not test another client without a word.
func FindClientDir() (string, error) {
	if envPath := os.Getenv("LIVETEMPLATE_CLIENT_DIR"); envPath != "" {
		if _, err := os.Stat(filepath.Join(envPath, "oracle-server.js")); err != nil {
			return "", fmt.Errorf("LIVETEMPLATE_CLIENT_DIR has no client: %w", err)
		}
		return envPath, nil
	}

	candidates := []string{
		"./client",           // CI: client checked out as subdirectory
		"../client",          // Local: sibling directory
		"../../client",       // Local: from internal/fuzz/invariants
		"../../../client",    // Local: deeper nesting
		"../../../../client", // Local: even deeper
	}

	for _, candidate := range candidates {
		absPath, err := filepath.Abs(candidate)
		if err != nil {
			continue
		}
		if _, err := os.Stat(filepath.Join(absPath, "oracle-server.js")); err == nil {
			return absPath, nil
		}
	}

	return "", errors.New("could not find TypeScript client directory with oracle-server.js (set LIVETEMPLATE_CLIENT_DIR to override)")
}
