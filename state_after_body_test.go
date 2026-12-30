package livetemplate

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// bodyController has its data in a database. The state has no lvt:"persist" field.
type bodyController struct {
	price   atomic.Int32
	mounts  atomic.Int32
	uploads atomic.Int32
	refuses atomic.Bool
}

type bodyState struct{ Price, Paid int }

func (c *bodyController) Mount(s bodyState, _ *Context) (bodyState, error) {
	c.mounts.Add(1)
	s.Price = int(c.price.Load())
	if c.refuses.Load() {
		return s, ErrNotFound
	}
	return s, nil
}

func (c *bodyController) Raise(s bodyState, _ *Context) (bodyState, error) {
	s.Price = int(c.price.Add(1))
	return s, nil
}

func (c *bodyController) Pay(s bodyState, _ *Context) (bodyState, error) {
	s.Paid = s.Price
	return s, nil
}

func (c *bodyController) SignOut(s bodyState, ctx *Context) (bodyState, error) {
	return s, ctx.EndSession()
}

func (c *bodyController) OnUpload(p *UploadPart, _ *Context) error {
	c.uploads.Add(1)
	_, err := io.Copy(io.Discard, p)
	return err
}

const bodyPage = `<p>price-{{.Price}}</p><p>paid-{{.Paid}}</p>`

// A click changes a value in the database while a file arrives. The action with the file sees
// the new value, because Mount ran after the body.
func TestStateAfterBody(t *testing.T) {
	for _, mode := range []UploadMode{UploadModeVolume, UploadModeProxied} {
		t.Chdir(t.TempDir())
		c := &bodyController{}
		srv, _, _ := setupTopicServerH(t, c, AsState(&bodyState{}), bodyPage, WithAuthenticator(headerGroupAuth{}),
			WithUpload("doc", UploadConfig{MaxFileSize: 10000, Mode: mode}))
		p := loadPageOf(t, srv, "/", "g1")
		data, contentType := fileForm("pay", "a.txt", 5000)
		body := &slowBody{rest: bytes.NewReader(data), start: 200, wait: make(chan struct{})}
		done := make(chan answered, 1)
		go func() { done <- p.sendFile(context.Background(), body, contentType, 0) }()
		time.Sleep(50 * time.Millisecond) // the server has the start of the body
		p.post(t, "/", "raise", "", "")
		close(body.wait)
		got := receive(t, "the answer", done)
		wantStatus(t, "the form", got, http.StatusOK)
		if !strings.Contains(got.body, `"1":"1"`) {
			t.Errorf("the action with the file did not see the new price: %s", got.body)
		}
	}
}

// Mount refuses a person before the file arrives, so OnUpload never runs. An action without a
// file is refused too. The start of a Direct upload gives no address.
func TestMountRefusesBeforeTheBody(t *testing.T) {
	c := &bodyController{}
	srv, _, h := setupTopicServerH(t, c, AsState(&bodyState{}), bodyPage, WithAuthenticator(headerGroupAuth{}),
		WithUpload("doc", UploadConfig{MaxFileSize: 10000, Mode: UploadModeProxied}),
		WithUpload("direct", UploadConfig{MaxFileSize: 10000, Mode: UploadModeDirect, External: &mockPresigner{meta: UploadMeta{Uploader: "s3", URL: "https://cdn.example/a.txt"}}}))
	(&process{}).add(h.(*liveHandler)) // EndSession must not wait for the stores of other tests
	p := loadPageOf(t, srv, "/", "g1")
	data, contentType := fileForm("pay", "a.txt", 5000)
	send := func() answered { return p.sendFile(t.Context(), bytes.NewReader(data), contentType, 0) }

	loadPageOf(t, srv, "/", "g1").post(t, "/", "signOut", "", "")
	wantStatus(t, "a page from before a sign-out", send(), http.StatusGone)
	p = loadPageOf(t, srv, "/", "g1")
	c.refuses.Store(true)
	wantStatus(t, "a person without the right", send(), http.StatusNotFound)
	if n := c.uploads.Load(); n != 0 {
		t.Errorf("OnUpload ran %d times for a request that core refuses", n)
	}
	header := http.Header{"Accept": {"application/json"}, "Content-Type": {"application/json"}, pageHeader: {p.token}}
	for name, request := range map[string]struct{ phase, body string }{
		"the start of an upload": {"start", `{"action":"upload_start","upload_name":"direct","files":[{"name":"a.txt","type":"text/plain","size":5}]}`},
		"an action":              {"", `{"action":"raise"}`},
	} {
		header.Set(uploadPhaseHeader, request.phase)
		resp, text := p.do(t, http.MethodPost, "/", strings.NewReader(request.body), header)
		if resp.StatusCode != http.StatusNotFound || strings.Contains(text, "cdn.example") {
			t.Errorf("%s: status %d: %s", name, resp.StatusCode, text)
		}
	}
	if c.price.Load() != 0 {
		t.Error("the action ran")
	}
}
