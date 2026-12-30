package livetemplate

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/livetemplate/livetemplate/inspect"
)

type sizeState struct{ Length int }

type sizeController struct{}

func (sizeController) Save(s sizeState, ctx *Context) (sizeState, error) {
	s.Length = len(ctx.GetString("text"))
	return s, nil
}

func sizeServer(t *testing.T, opts ...Option) string {
	t.Helper()
	opts = append([]Option{WithAuthenticator(&fixedGroupAuth{groupID: strings.ReplaceAll(t.Name(), "/", "-")})}, opts...)
	srv := httptest.NewServer(Must(New("size", append(opts, WithParseText(`<p>{{.Length}}</p>`))...)).Handle(sizeController{}, AsState(&sizeState{})))
	t.Cleanup(srv.Close)
	return srv.URL
}

// saveMessage has exactly size bytes.
func saveMessage(size int) (message string, text int) {
	const before, after = `{"action":"save","data":{"text":"`, `"}}`
	text = size - len(before) - len(after)
	return before + strings.Repeat("x", text) + after, text
}

func TestMaxMessageSize(t *testing.T) {
	for _, tc := range []struct {
		name  string
		opts  []Option
		limit int
	}{
		{"by default", nil, 1 << 20},
		{"with an option", []Option{WithMaxMessageSize(5000)}, 5000},
		{"with compression", []Option{WithWebSocketCompression()}, 1 << 20},
		{"with a large chunk of an upload", []Option{WithMaxMessageSize(5000), WithUpload("scan", UploadConfig{ChunkSize: 9000})}, 12000 + 4<<10},
		{"with the answers of the visualiser", []Option{WithInspect(inspect.NewRecorder(inspect.Info{}, nil))}, inspect.MaxAnswer},
	} {
		t.Run(tc.name, func(t *testing.T) {
			url := "ws" + strings.TrimPrefix(sizeServer(t, tc.opts...), "http")
			dialer := websocket.Dialer{EnableCompression: true}
			ws, _, err := dialer.Dial(url, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = ws.Close() }()
			if err := ws.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
				t.Fatal(err)
			}
			read := func() (string, error) {
				_, b, err := ws.ReadMessage()
				return string(b), err
			}
			if _, err := read(); err != nil {
				t.Fatal(err)
			}
			message, text := saveMessage(tc.limit)
			if err := ws.WriteMessage(websocket.TextMessage, []byte(message)); err != nil {
				t.Fatal(err)
			}
			if answer, err := read(); err != nil || !strings.Contains(answer, fmt.Sprintf(`"0":"%d"`, text)) {
				t.Fatalf("a message of the largest size gives %q, %v", answer, err)
			}
			message, _ = saveMessage(tc.limit + 1)
			if err := ws.WriteMessage(websocket.TextMessage, []byte(message)); err != nil {
				t.Fatal(err)
			}
			answer, err := read()
			var closed *websocket.CloseError
			if !errors.As(err, &closed) || closed.Code != WSCloseMessageTooBig {
				t.Errorf("a message with one more byte gives %q, %v", answer, err)
			}
		})
	}
}

// TestHugeMessageNeedsNoMemory: a compressed message of a few KB would need 256 MB.
func TestHugeMessageNeedsNoMemory(t *testing.T) {
	url := "ws" + strings.TrimPrefix(sizeServer(t, WithWebSocketCompression()), "http")
	dialer := websocket.Dialer{EnableCompression: true}
	ws, _, err := dialer.Dial(url, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ws.Close() }()
	if err := ws.SetReadDeadline(time.Now().Add(20 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ws.ReadMessage(); err != nil {
		t.Fatal(err)
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	w, err := ws.NextWriter(websocket.TextMessage)
	if err != nil {
		t.Fatal(err)
	}
	part := bytes.Repeat([]byte("x"), 1<<20)
	for range 256 {
		if _, err := w.Write(part); err != nil {
			break // the server closed the connection
		}
	}
	_ = w.Close()
	if _, _, err := ws.ReadMessage(); err == nil {
		t.Error("the connection is still open")
	}
	runtime.ReadMemStats(&after)
	if used := (after.TotalAlloc - before.TotalAlloc) >> 20; used > 32 {
		t.Errorf("the message needed %d MB", used)
	}
}

func TestMaxMessageSizeOverHTTP(t *testing.T) {
	t.Parallel()
	url := sizeServer(t, WithMaxMessageSize(5000))
	for size, want := range map[int]int{5000: http.StatusOK, 5001: http.StatusRequestEntityTooLarge} {
		message, _ := saveMessage(size)
		req, err := http.NewRequest(http.MethodPost, url, strings.NewReader(message))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if res.StatusCode != want {
			t.Errorf("a body of %d bytes gives the status %d", size, res.StatusCode)
		}
	}
}

// TestLargeChunkFits: the client sends chunks of the size that the server names.
func TestLargeChunkFits(t *testing.T) {
	const size = 2 << 20
	u := newUploader(t, UploadConfig{MaxFileSize: size, ChunkSize: size})
	id := u.start(size)[0]
	u.chunk(id, size)
	u.complete(id)
	u.wait(fmt.Sprintf("%d]", size))
}
