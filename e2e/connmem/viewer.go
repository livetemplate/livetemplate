package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

const patience = 30 * time.Second

func readMemory(base string) (memory, error) {
	return read[memory](base + "/memory")
}

func read[T any](url string) (v T, err error) {
	body, err := get(url)
	if err != nil {
		return v, err
	}
	return v, json.Unmarshal(body, &v)
}

// openPages opens each page as a new browser does: a page load, and then a
// WebSocket with its cookie. It returns the open ones also after an error.
func openPages(base string, n int) ([]*websocket.Conn, error) {
	var pages []*websocket.Conn
	for range n {
		page, err := openPage(base)
		if err != nil {
			return pages, fmt.Errorf("page %d: %w", len(pages)+1, err)
		}
		pages = append(pages, page)
	}
	return pages, nil
}

func openPage(base string) (*websocket.Conn, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	browser := http.Client{Jar: jar, Transport: &http.Transport{DisableKeepAlives: true}}
	resp, err := browser.Get(base + "/")
	if err != nil {
		return nil, err
	}
	_, err = io.Copy(io.Discard, resp.Body)
	if err := errors.Join(err, resp.Body.Close()); err != nil {
		return nil, err
	}
	dialer := websocket.Dialer{Jar: jar, HandshakeTimeout: patience}
	page, _, err := dialer.Dial("ws"+strings.TrimPrefix(base, "http")+"/", http.Header{"Origin": {base}})
	if err != nil {
		return nil, err
	}
	if err := receive(page); err != nil {
		return nil, errors.Join(err, page.Close())
	}
	return page, nil
}

// receive reads one message, which must change the page.
func receive(page *websocket.Conn) error {
	if err := page.SetReadDeadline(time.Now().Add(patience)); err != nil {
		return err
	}
	_, message, err := page.ReadMessage()
	if err != nil {
		return err
	}
	var m struct {
		Tree map[string]any
		Meta *struct{ Success bool }
	}
	if err := json.Unmarshal(message, &m); err != nil {
		return err
	}
	if len(m.Tree) == 0 || m.Meta != nil && !m.Meta.Success {
		return fmt.Errorf("a message without an update: %.200s", message)
	}
	return nil
}

// waitForStreams waits until the server has n running streams. They start
// after the first tree.
func waitForStreams(base string, n int) error {
	for end := time.Now().Add(patience); ; time.Sleep(20 * time.Millisecond) {
		now, err := read[int](base + "/streams")
		if err != nil || now == n {
			return err
		}
		if time.Now().After(end) {
			return fmt.Errorf("%d of %d streams run", now, n)
		}
	}
}

// update changes each page once: with an event of its first stream, or with an
// action of the viewer if it has no streams. It waits until all pages have it.
func update(base string, pages []*websocket.Conn, streams bool, n int) error {
	if streams {
		if _, err := get(fmt.Sprintf("%s/publish?n=%d", base, n)); err != nil {
			return err
		}
	} else {
		for _, page := range pages {
			if err := page.WriteJSON(map[string]any{"action": "score", "data": map[string]int{"n": n}, "n": n}); err != nil {
				return err
			}
		}
	}
	for i, page := range pages {
		if err := receive(page); err != nil {
			return fmt.Errorf("page %d: %w", i+1, err)
		}
	}
	return nil
}

func closePages(pages []*websocket.Conn) error {
	var err error
	for _, page := range pages {
		err = errors.Join(err, page.Close())
	}
	return err
}
