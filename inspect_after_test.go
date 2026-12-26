package livetemplate

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/livetemplate/livetemplate/inspect"
)

// holdChecks is what the checks of an update wait for, or nil.
var holdChecks atomic.Pointer[chan struct{}]

// failChecks makes each check panic.
var failChecks atomic.Bool

func init() {
	beforeChecks = func() {
		if c := holdChecks.Load(); c != nil {
			<-*c
		}
		if failChecks.Load() {
			panic("a check with a bug")
		}
	}
}

// hold stops all checks until release or the end of the test.
func hold(t *testing.T) (release func()) {
	c := make(chan struct{})
	holdChecks.Store(&c)
	release = func() {
		if holdChecks.CompareAndSwap(&c, nil) {
			close(c)
		}
	}
	t.Cleanup(release)
	return release
}

// TestChecksAfterTheWrite: the browser has its message before the checks of Diff and
// Encode start, and the next request over HTTP does not wait for them. The record is
// complete only after them, also when the browser answers first.
func TestChecksAfterTheWrite(t *testing.T) {
	passed := func(t *testing.T, r inspect.Record) {
		t.Helper()
		for _, id := range []string{"diff", "encode"} {
			if c := r.Stages[id].Check.Value; c == nil || !c.OK {
				t.Errorf("the check of %s in a complete record is %+v", id, c)
			}
		}
		// The browser of this test shows "x", so the fault is not on the server.
		if r.Fault.None || r.Fault.Value != nil {
			t.Errorf("the fault is %+v", r.Fault)
		}
	}
	t.Run("websocket", func(t *testing.T) {
		rec, ctrl := inspect.NewRecorder(inspect.Info{}, nil), &inspectCtrl{}
		done := make(chan inspect.Record, 10)
		rec.OnRecord(func(r inspect.Record) { done <- r })
		frames, ws := dialInspectApp(t, ctrl, WithInspect(rec))
		sendText(t, ws, answerTo(numberOf(t, waitFrame(t, frames)), "x"))
		<-done

		release := hold(t)
		sendText(t, ws, `{"action":"add","data":{"text":"a"}}`)
		sendText(t, ws, answerTo(numberOf(t, waitFrame(t, frames)), "x"))
		select {
		case <-done:
			t.Fatal("the record is complete, and its checks did not run")
		case <-time.After(50 * time.Millisecond):
		}
		release()
		select {
		case r := <-done:
			passed(t, r)
		case <-time.After(5 * time.Second):
			t.Fatal("no record")
		}
	})
	t.Run("http", func(t *testing.T) {
		rec := inspect.NewRecorder(inspect.Info{}, nil)
		tmpl := Must(New("page", WithParseText(inspectTemplate), WithWebSocketDisabled(), WithInspect(rec)))
		srv := httptest.NewServer(zipped(tmpl.Handle(&inspectCtrl{}, AsState(&inspectState{Title: "Today"}))))
		t.Cleanup(srv.Close) // after the release of hold
		jar, err := cookiejar.New(nil)
		if err != nil {
			t.Fatal(err)
		}
		client := &http.Client{Jar: jar, Timeout: 5 * time.Second}
		release := hold(t)
		for _, body := range []string{"", `{"action":"add","data":{"text":"a"}}`, `{"action":"add","data":{"text":"b"}}`} {
			method := "GET"
			if body != "" {
				method = "POST"
			}
			req, err := http.NewRequest(method, srv.URL, strings.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Accept", "application/json")
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Origin", srv.URL)
			resp, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			b, err := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if err != nil || !json.Valid(b) {
				t.Fatalf("the reply is %q, %v", b, err)
			}
			answerHTTP(t, client, srv.URL, b)
		}
		if n := len(rec.Records()); n != 0 {
			t.Errorf("%d records are complete, and no check ran", n)
		}
		release()
		for _, r := range records(t, rec, 3) {
			passed(t, r)
		}
	})
}

// zipped is a middleware that compresses each reply.
func zipped(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", "gzip")
		z := gzip.NewWriter(w)
		defer func() { _ = z.Close() }()
		next.ServeHTTP(zipWriter{w, z}, r)
	})
}

type zipWriter struct {
	http.ResponseWriter
	z io.Writer
}

func (w zipWriter) Write(b []byte) (int, error) { return w.z.Write(b) }

// TestInspectRefusal: when the template of the next page has an error, the record of
// an action has the refusal that the browser gets, and that of a push has no message.
func TestInspectRefusal(t *testing.T) {
	rec, ctrl := inspect.NewRecorder(inspect.Info{}, nil), &refusedCtrl{}
	done := make(chan inspect.Record, 10)
	rec.OnRecord(func(r inspect.Record) { done <- r })
	tmpl := Must(New("page", WithInspect(rec), WithPermissiveOriginCheck(), WithParseText(`<p>{{.Text}}</p>{{if .Bad}}{{index "" 5}}{{end}}`)))
	h := tmpl.Handle(ctrl, AsState(&refusedState{Text: "a"})).(*liveHandler)
	frames, ws := dialFrames(t, h)
	sendText(t, ws, answerTo(numberOf(t, waitFrame(t, frames)), "x"))
	<-done

	sendText(t, ws, `{"action":"break"}`)
	got := waitFrame(t, frames)
	if !strings.Contains(got, pageErrorText) {
		t.Fatalf("the browser got %s", got)
	}
	r := <-done
	down, encode := data[inspect.WireData](t, r, "down"), data[inspect.MessageData](t, r, "encode")
	if down.Message != got || down.Bytes != len(got) || down.Transport != "websocket" || encode.Message != got {
		t.Errorf("the browser got %s\nthe record has %+v and %+v", got, down, encode)
	}
	if r.Note != "Core refused the action, and the page did not change." || !r.Verdict.None || !r.Number.None || !r.Fault.None || !r.Extra.None || !slices.Equal(ruleAt(r, "retain", "p", "Page"), []string{"p0"}) {
		t.Errorf("the record of a refusal is %+v", r)
	}
	sum := 0
	for _, s := range *r.Sizes.Value {
		sum += s.Bytes
	}
	if sum != len(got) {
		t.Errorf("the sizes %+v have %d bytes, and the message has %d", *r.Sizes.Value, sum, len(got))
	}

	// The record of a refusal that core cannot send does not say that the browser has it.
	conn := h.registry.GetAll()[0]
	tr := newTrace(tmpl, "websocket", "x")
	_ = tr.failed(errors.New("a bug"))
	tr.refuses([]byte(got), "t2", errors.New("closed"))
	tr.finish()
	if r := <-done; !r.Stages["down"].Data.None || r.Note != "Core could not send the message." {
		t.Errorf("the record of a refusal that core did not send is %+v", r)
	}

	if err := h.sendUpdate(conn, refusedState{Bad: true}); err == nil {
		t.Fatal("a push of a page with an error succeeded")
	}
	waitFrame(t, frames)
	if r := <-done; r.Note != "The template has an error. Core told the browser, and the page did not change." || r.Stages["down"].Data.None || !r.Fault.None {
		t.Errorf("the record of a push with an error is %+v", r)
	}
	_ = h.sendUpdate(conn, refusedState{Bad: true})
	if r := <-done; r.Note != "Core sent no message." || !r.Stages["down"].Data.None || !r.Fault.None {
		t.Errorf("the record of a second push with an error is %+v", r)
	}
}

// TestInspectFirstTreeError: a socket whose first tree has an error gets a record too.
func TestInspectFirstTreeError(t *testing.T) {
	rec := inspect.NewRecorder(inspect.Info{}, nil)
	done := make(chan inspect.Record, 10)
	rec.OnRecord(func(r inspect.Record) { done <- r })
	tmpl := Must(New("page", WithInspect(rec), WithPermissiveOriginCheck(), WithParseText(`{{if .Bad}}{{index "" 5}}{{end}}`)))
	dialFrames(t, tmpl.Handle(&refusedCtrl{}, AsState(&refusedState{Bad: true})))
	select {
	case r := <-done:
		if r.Note != "Core sent no message." || r.Title != "First tree" {
			t.Errorf("the record is %+v", r)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no record")
	}
}

type refusedState struct {
	Text string
	Bad  bool
}

type refusedCtrl struct{}

func (*refusedCtrl) Break(s refusedState, _ *Context) (refusedState, error) {
	s.Bad = true
	return s, nil
}
