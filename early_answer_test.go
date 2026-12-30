package livetemplate

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type earlyController struct{ refuses string }

func (c *earlyController) Mount(s struct{}, ctx *Context) (struct{}, error) {
	switch c.refuses {
	case "error":
		return s, errors.New("no right")
	case "not found":
		return s, ErrNotFound
	case "topic":
		return s, ctx.Subscribe("secret")
	case "redirect":
		return s, ctx.Redirect("/login", http.StatusSeeOther)
	case "panic":
		panic("boom")
	}
	return s, nil
}

func (c *earlyController) Save(s struct{}, _ *Context) (struct{}, error) { return s, nil }

type refusingAuthenticator struct{ AnonymousAuthenticator }

func (refusingAuthenticator) Identify(*http.Request) (string, error) { return "", errors.New("no") }

// hiddenWriter is middleware that has no Unwrap.
type hiddenWriter struct{ http.ResponseWriter }

// sendAll sends a request as a browser does: first all of it, and only then it reads the answer.
func sendAll(address, header string, size int, slow time.Duration) (*http.Response, error) {
	conn, err := net.Dial("tcp", address)
	if err != nil {
		return nil, err
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
	if _, err := fmt.Fprintf(conn, "POST / HTTP/1.1\r\nHost: %s\r\nContent-Length: %d\r\n%s\r\n", address, size, header); err != nil {
		return nil, err
	}
	const parts = 16
	for range parts {
		if _, err := conn.Write(make([]byte, size/parts)); err != nil {
			return nil, err
		}
		time.Sleep(slow / parts)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		return nil, err
	}
	_, err = io.Copy(io.Discard, resp.Body)
	return resp, err
}

const largeBody = 32 << 20 // more than the buffers of the network take

// Core answers before it read the body. The browser still gets the answer, and not an error of
// the network.
func TestAnswerBeforeTheBody(t *testing.T) {
	const form = "Content-Type: multipart/form-data; boundary=X\r\n"
	upload := WithUpload("doc", UploadConfig{})
	for _, tc := range []struct {
		name, header, refuses string
		options               []Option
		guard                 error
		status                int
	}{
		{name: "origin", header: form + "Origin: http://other.example\r\n", options: []Option{WithAllowedOrigins([]string{"http://a.example"})}, status: 403},
		{name: "login", header: form, options: []Option{WithAuthenticator(&refusingAuthenticator{})}, status: 401},
		{name: "Mount, error", header: form, refuses: "error", status: 500},
		{name: "Mount, panic", header: form, refuses: "panic", status: 500},
		{name: "Mount, not found", header: form, refuses: "not found", status: 404},
		{name: "Mount, topic", header: form, refuses: "topic", status: 403},
		{name: "Mount, redirect", header: form, refuses: "redirect", status: 303},
		{name: "guard", header: form, guard: errors.New("no"), status: 403},
		{name: "guard, not found", header: form, guard: ErrNotFound, status: 404},
		{name: "size of a message", header: "Content-Type: application/json\r\n", options: []Option{WithMaxMessageSize(5000)}, status: 413},
		{name: "start of an upload", header: "Content-Type: application/json\r\nX-Lvt-Upload: start\r\n", status: 400},
		{name: "a body that is no form", header: form, status: 400},
	} {
		for _, hidden := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, middleware %v", tc.name, hidden), func(t *testing.T) {
				t.Parallel()
				tmpl := Must(New("early", append([]Option{WithParseText("<p>a</p>"), upload,
					WithTopicACL(func(topic, _ string, _ *http.Request) (bool, error) { return topic != "secret", nil })}, tc.options...)...))
				h := tmpl.Handle(&earlyController{tc.refuses}, AsState(&struct{}{}), WithActionGuard(func(*Context) error { return tc.guard }))
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if hidden {
						w = hiddenWriter{w}
					}
					h.ServeHTTP(w, r)
				}))
				defer server.Close()
				resp, err := sendAll(strings.TrimPrefix(server.URL, "http://"), tc.header, largeBody, 0)
				if err != nil {
					t.Fatal(err)
				}
				if resp.StatusCode != tc.status {
					t.Errorf("the status is %d, want %d", resp.StatusCode, tc.status)
				}
			})
		}
	}
}

func TestReadRest(t *testing.T) {
	start := func(t *testing.T, limit time.Duration, change func(*http.Server)) (address string, took chan time.Duration) {
		took = make(chan time.Duration, 1)
		server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			start := time.Now()
			readRest(w, r, r.Body, limit)
			took <- time.Since(start)
		}))
		if change != nil {
			change(server.Config)
		}
		server.Start()
		t.Cleanup(server.Close)
		return strings.TrimPrefix(server.URL, "http://"), took
	}
	t.Run("a slow body and a short WriteTimeout", func(t *testing.T) {
		address, _ := start(t, 10*time.Second, func(s *http.Server) { s.WriteTimeout = 200 * time.Millisecond })
		resp, err := sendAll(address, "", largeBody, time.Second)
		if err != nil || resp.StatusCode != http.StatusSeeOther {
			t.Errorf("%v, %v", resp, err)
		}
	})
	t.Run("the same with HTTP/2", func(t *testing.T) {
		server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			readRest(w, r, r.Body, 10*time.Second)
		}))
		server.EnableHTTP2, server.Config.WriteTimeout = true, 200*time.Millisecond
		server.StartTLS()
		defer server.Close()
		body, end := io.Pipe()
		go func() {
			for range 10 {
				time.Sleep(50 * time.Millisecond)
				_, _ = end.Write(make([]byte, 100<<10))
			}
			_ = end.Close()
		}()
		client := server.Client()
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		resp, err := client.Post(server.URL, "", body)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		if _, err := io.Copy(io.Discard, resp.Body); err != nil || resp.ProtoMajor != 2 || resp.StatusCode != http.StatusSeeOther {
			t.Errorf("%v, %v", resp, err)
		}
	})
	stalled := func(t *testing.T, address, header string, size int64) net.Conn {
		conn, err := net.Dial("tcp", address)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
		if _, err := fmt.Fprintf(conn, "POST / HTTP/1.1\r\nHost: a\r\nContent-Length: %d\r\n%s\r\n", size, header); err != nil {
			t.Fatal(err)
		}
		return conn
	}
	for _, tc := range []struct {
		name   string
		limit  time.Duration
		header string
		change func(*http.Server)
		least  time.Duration
	}{
		{name: "a client that sends nothing", limit: 300 * time.Millisecond, least: 300 * time.Millisecond},
		{name: "a shorter ReadTimeout", limit: time.Minute, change: func(s *http.Server) { s.ReadTimeout = 300 * time.Millisecond }, least: 200 * time.Millisecond},
		{name: "a client that waits for the answer", limit: time.Minute, header: "Expect: 100-continue\r\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			address, took := start(t, tc.limit, tc.change)
			resp, err := http.ReadResponse(bufio.NewReader(stalled(t, address, tc.header, largeBody)), nil)
			if err != nil || resp.StatusCode != http.StatusSeeOther {
				t.Fatalf("%v, %v", resp, err)
			}
			if d := <-took; d < tc.least || d > 5*time.Second {
				t.Errorf("core read for %v", d)
			}
		})
	}
	for _, hidden := range []bool{false, true} {
		t.Run(fmt.Sprintf("a client that never stops, middleware %v", hidden), func(t *testing.T) {
			address, took := start(t, 300*time.Millisecond, func(s *http.Server) {
				if h := s.Handler; hidden {
					s.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { h.ServeHTTP(hiddenWriter{w}, r) })
				}
			})
			conn := stalled(t, address, "", 1<<40)
			go func() { _, _ = io.Copy(conn, &endless{}) }()
			select {
			case <-took:
			case <-time.After(5 * time.Second):
				t.Error("core does not stop")
			}
		})
	}
}

type endless struct{}

func (*endless) Read(p []byte) (int, error) { time.Sleep(time.Millisecond); return len(p), nil }
