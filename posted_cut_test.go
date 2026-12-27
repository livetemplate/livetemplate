package livetemplate

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// limitedBody ends the request in the middle of the body, as the time limit of middleware
// does. If it cuts, net/http also throws a part of the body away.
type limitedBody struct {
	io.ReadCloser
	end  context.CancelFunc
	cuts bool
	read int
}

func (b *limitedBody) Read(p []byte) (int, error) {
	if b.read > 20_000 && b.end != nil {
		b.end()
		b.end = nil
		if b.cuts {
			_, _ = io.CopyN(io.Discard, b.ReadCloser, 10_000)
		}
	}
	n, err := b.ReadCloser.Read(p[:min(len(p), 5_000)])
	b.read += n
	return n, err
}

// unknownWriter hides the writer of net/http, as http.TimeoutHandler does.
type unknownWriter struct{ http.ResponseWriter }

// The method gets the whole file, also after a time limit, or it does not run.
func TestPostedFileIsWhole(t *testing.T) {
	for name, test := range map[string]struct {
		cuts, noLength, noToken bool
		runs                    int32
	}{
		"whole":                       {runs: 1},
		"whole, without a length":     {noLength: true, runs: 1},
		"cut":                         {cuts: true},
		"cut, without a length":       {cuts: true, noLength: true},
		"whole, from an older client": {noToken: true, runs: 1},
		"cut, from an older client":   {cuts: true, noToken: true},
	} {
		t.Run(name, func(t *testing.T) {
			s := newFileServer(t)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost {
					ctx, end := context.WithCancel(r.Context())
					defer end()
					r = r.WithContext(ctx)
					r.Body = &limitedBody{ReadCloser: r.Body, end: end, cuts: test.cuts}
					if test.cuts {
						w = unknownWriter{w}
					}
				}
				s.Config.Handler.ServeHTTP(w, r)
			}))
			t.Cleanup(srv.Close)
			p := loadPageOf(t, srv, "/", "g1")
			n := 1
			if test.noToken {
				p, n = &browserPage{srv: srv, group: "g1"}, 0
			} else {
				p.connect(t, "/")
			}
			form, contentType := fileForm("save", "a.txt", 60_000)
			var body io.Reader = bytes.NewReader(form)
			if test.noLength {
				body = io.MultiReader(body)
			}
			got := p.sendFile(t.Context(), body, contentType, n)
			if runs := s.c.runs.Load(); runs != test.runs || (got.status < 300) != (runs == 1) {
				t.Errorf("status %d, and the method ran %d times, want %d: %s", got.status, runs, test.runs, got.body)
			}
		})
	}
}
