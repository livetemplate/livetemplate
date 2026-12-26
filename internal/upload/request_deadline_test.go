package upload

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/livetemplate/livetemplate/internal/uploadtypes"
)

type readResult struct {
	form *Form
	err  error
	took time.Duration
}

// formServer reads one form for each request, and then runs action. The reader waits 1 s
// for each 64 KB.
func formServer(t *testing.T, h2 bool, readLimit, writeLimit time.Duration, target *testTarget, action func(*http.Request)) (*httptest.Server, chan readResult) {
	t.Helper()
	results := make(chan readResult, 10)
	reader := &RequestReader{wait: time.Second}
	return startServer(t, h2, readLimit, writeLimit, func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		form, err := reader.Read(w, r, target.FormTarget)
		took := time.Since(start)
		if err == nil && action != nil {
			action(r)
		}
		results <- readResult{form, err, took}
		LimitAnswer(w, r)
		_, _ = fmt.Fprintf(w, "read: %v", err)
	}), results
}

func startServer(t *testing.T, h2 bool, readLimit, writeLimit time.Duration, handle http.HandlerFunc) *httptest.Server {
	t.Helper()
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h2 != (r.ProtoMajor == 2) {
			t.Errorf("the protocol is %s", r.Proto)
		}
		handle(w, r)
	}))
	server.EnableHTTP2 = h2
	server.Config.ReadTimeout, server.Config.WriteTimeout = readLimit, writeLimit
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	if h2 {
		server.StartTLS()
	} else {
		server.Start()
	}
	t.Cleanup(server.Close)
	return server
}

// post sends the pieces of a body with a pause after each one, until the server ends it.
func post(server *httptest.Server, pause time.Duration, pieces ...string) (string, error) {
	body, w := io.Pipe()
	go func() {
		for _, piece := range pieces {
			if _, err := io.WriteString(w, piece); err != nil {
				return
			}
			time.Sleep(pause)
		}
		_ = w.Close()
	}()
	defer func() { _ = body.CloseWithError(io.ErrClosedPipe) }()
	r, err := http.NewRequest(http.MethodPost, server.URL, body)
	if err != nil {
		return "", err
	}
	r.Header.Set("Content-Type", "multipart/form-data; boundary=XX")
	res, err := server.Client().Do(r)
	if err != nil {
		return "", err
	}
	defer func() { _ = res.Body.Close() }()
	answer, err := io.ReadAll(res.Body)
	return string(answer), err
}

// pieces is a form with one file of 900 KB in 30 pieces.
func pieces(field string) []string {
	head, tail, _ := strings.Cut(formBody(file(field, "a.bin", "|")), "|")
	all := []string{head}
	for range 30 {
		all = append(all, strings.Repeat("a", 30<<10))
	}
	return append(all, tail)
}

func TestReadDeadline(t *testing.T) {
	const pause = 100 * time.Millisecond // so the body needs more than 3 s
	streamTarget := func(t *testing.T) *testTarget {
		target := newTestTarget(t)
		fields := target.Config
		target.Config = func(field string) (c uploadtypes.UploadConfig, ok bool) {
			c, ok = fields(field)
			c.MaxFileSize = 0
			return c, ok
		}
		target.Stream = func(_ FormFile, content io.Reader, _ *Form) error {
			if _, err := io.CopyN(io.Discard, content, 300<<10); err != nil {
				return err
			}
			time.Sleep(1500 * time.Millisecond)
			_, err := io.Copy(io.Discard, content)
			return err
		}
		return target
	}

	for _, h2 := range []bool{false, true} {
		for _, write := range []time.Duration{0, time.Second} {
			name := fmt.Sprintf("HTTP/2 %v, write limit %v, ", h2, write)
			for _, field := range []string{"doc", "stream"} {
				t.Run(name+"a slow body for "+field, func(t *testing.T) {
					t.Parallel()
					// No read limit and no write limit is left here.
					action := func(r *http.Request) {
						time.Sleep(1300 * time.Millisecond)
						if err := r.Context().Err(); err != nil {
							t.Errorf("the context of the action ended: %v", err)
						}
					}
					server, results := formServer(t, h2, time.Second, write, streamTarget(t), action)
					answer, err := post(server, pause, pieces(field)...)
					if answer != "read: <nil>" {
						t.Fatalf("answer %q, %v", answer, err)
					}
					if got := <-results; got.form.Files[0].ClientSize != 900<<10 || got.took < 2*time.Second {
						t.Errorf("%d bytes after %v", got.form.Files[0].ClientSize, got.took)
					}
				})
			}
		}

		t.Run(fmt.Sprintf("HTTP/2 %v, the app stops in a small file", h2), func(t *testing.T) {
			t.Parallel()
			target := newTestTarget(t)
			target.Stream = func(_ FormFile, content io.Reader, _ *Form) error {
				time.Sleep(1500 * time.Millisecond)
				_, err := io.Copy(io.Discard, content)
				return err
			}
			server, _ := formServer(t, h2, time.Second, 0, target, nil)
			head, tail, _ := strings.Cut(formBody(file("stream", "a", "a|a")), "|")
			if answer, err := post(server, 900*time.Millisecond, head, "a", tail); answer != "read: <nil>" {
				t.Errorf("answer %q, %v", answer, err)
			}
		})

		t.Run(fmt.Sprintf("HTTP/2 %v, a middleware gives the route a different write limit", h2), func(t *testing.T) {
			t.Parallel()
			target := newTestTarget(t)
			server := startServer(t, h2, time.Second, time.Second, func(w http.ResponseWriter, r *http.Request) {
				_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(100 * time.Millisecond))
				_, err := new(RequestReader).Read(w, r, target.FormTarget)
				time.Sleep(200 * time.Millisecond)
				LimitAnswer(w, r)
				_, _ = fmt.Fprintf(w, "read: %v", err)
			})
			if answer, err := post(server, 0, formBody(file("doc", "a", "a"))); answer != "read: <nil>" {
				t.Errorf("answer %q, %v", answer, err)
			}
		})

		for _, field := range []string{"doc", "other"} {
			t.Run(fmt.Sprintf("HTTP/2 %v, a browser that does not read the answer to %s", h2, field), func(t *testing.T) {
				t.Parallel()
				target, took := newTestTarget(t), make(chan time.Duration, 1)
				server := startServer(t, h2, time.Second, time.Second, func(w http.ResponseWriter, r *http.Request) {
					if _, err := new(RequestReader).Read(w, r, target.FormTarget); err == nil {
						LimitAnswer(w, r) // after an error, Read did it
					}
					start := time.Now()
					for {
						if _, err := w.Write(make([]byte, 1<<20)); err != nil {
							took <- time.Since(start)
							return
						}
					}
				})
				res, err := server.Client().Post(server.URL, "multipart/form-data; boundary=XX", strings.NewReader(formBody(file(field, "a", "a"))))
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = res.Body.Close() }()
				select {
				case d := <-took:
					if d < 500*time.Millisecond {
						t.Errorf("the answer ended after %v", d)
					}
				case <-time.After(5 * time.Second):
					t.Error("the answer has no write limit")
				}
			})
		}

		t.Run(fmt.Sprintf("HTTP/2 %v, one byte after the other", h2), func(t *testing.T) {
			t.Parallel()
			target := newTestTarget(t)
			server, results := formServer(t, h2, time.Second, 0, target, nil)
			head, _, _ := strings.Cut(formBody(file("kept", "a", "|")), "|")
			_, _ = post(server, 200*time.Millisecond, append([]string{head}, strings.Split(strings.Repeat("a", 100), "")...)...)
			got := <-results
			if !errors.Is(got.err, os.ErrDeadlineExceeded) || got.took > 5*time.Second {
				t.Errorf("%v after %v", got.err, got.took)
			}
			if left := target.onDisk(t); len(left) > 0 {
				t.Errorf("%d files stay", len(left))
			}
		})
	}
}

// net/http reads the rest of a body after the answer. A browser that stops there must
// not hold the connection.
func TestReadStalledRest(t *testing.T) {
	whole := formBody(file("doc", "a", "a"))
	before := runtime.NumGoroutine()
	t.Run("all", func(t *testing.T) {
		for name, body := range map[string]string{
			"a refused form":         formBody(file("other", "a", "a")),
			"no form":                "nothing",
			"more after a form":      whole,
			"the middle of a file":   whole[:len(whole)-len("a\r\n--XX--\r\n")],
			"much more after a form": whole + strings.Repeat("a", 100<<10),
		} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				server, _ := formServer(t, false, 0, 0, newTestTarget(t), nil)
				conn, err := net.Dial("tcp", server.Listener.Addr().String())
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = conn.Close() }()
				_, _ = fmt.Fprintf(conn, "POST / HTTP/1.1\r\nHost: a\r\nContent-Type: multipart/form-data; boundary=XX\r\nContent-Length: %d\r\n\r\n%s", len(body)+100, body)
				if err := conn.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
					t.Fatal(err)
				}
				answer, err := io.ReadAll(conn)
				if err != nil || !bytes.Contains(answer, []byte("read: ")) {
					t.Errorf("the connection stays open after %q: %v", answer, err)
				}
			})
		}
	})
	for range 100 {
		if runtime.NumGoroutine() <= before {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Errorf("%d goroutines, and %d before", runtime.NumGoroutine(), before)
}

// wrapped is the ResponseWriter of a middleware without Unwrap.
type wrapped struct{ http.ResponseWriter }

func TestReadDeadlineWithoutUnwrap(t *testing.T) {
	var logs bytes.Buffer
	old := slog.Default()
	defer slog.SetDefault(old)
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))

	target, reader := newTestTarget(t), &RequestReader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, err := reader.Read(wrapped{w}, r, target.FormTarget)
		_, _ = fmt.Fprintf(w, "read: %v", err)
	}))
	for range 3 {
		if answer, err := post(server, 0, formBody(file("doc", "a", "a"))); answer != "read: <nil>" {
			t.Errorf("answer %q, %v", answer, err)
		}
	}
	server.Close()
	if n := strings.Count(logs.String(), "Unwrap"); n != 1 {
		t.Errorf("%d warnings, want 1:\n%s", n, logs.String())
	}
}

// Many requests can wait for bytes at the same moment, so each one must hold little.
func TestReadHeldMemory(t *testing.T) {
	const requests = 200
	target := newTestTarget(t)
	head, _, _ := strings.Cut(formBody(file("doc", "a", "abc|")), "|")
	for name, sent := range map[string]string{"no byte of the body": "", "the start of a file": head} {
		t.Run(name, func(t *testing.T) {
			waiting := make(chan struct{}, requests)
			server := startServer(t, false, 0, 0, func(w http.ResponseWriter, r *http.Request) {
				waiting <- struct{}{}
				_, _ = new(RequestReader).Read(w, r, target.FormTarget)
			})
			before := usedMemory()
			for range requests {
				conn, err := net.Dial("tcp", server.Listener.Addr().String())
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = conn.Close() }()
				_, _ = fmt.Fprintf(conn, "POST / HTTP/1.1\r\nHost: a\r\nContent-Type: multipart/form-data; boundary=XX\r\nContent-Length: 1000000000\r\n\r\n%s", sent)
			}
			for range requests {
				<-waiting
			}
			time.Sleep(200 * time.Millisecond)
			if held := (usedMemory() - before) / requests >> 10; held > 50 {
				t.Errorf("a request that waits holds %d KB", held)
			}
		})
	}
}

func usedMemory() int64 {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return int64(m.HeapAlloc + m.StackInuse)
}
