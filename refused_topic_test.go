package livetemplate

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/livetemplate/livetemplate/internal/observe"
)

type refusedTopicState struct{ Secret string }

// refusedTopicController loads the data before it asks for the topic, as an app can do.
type refusedTopicController struct{ acted *bool }

func (refusedTopicController) Mount(s refusedTopicState, ctx *Context) (refusedTopicState, error) {
	s.Secret = "salary"
	return s, ctx.Subscribe("room/1")
}

func (c refusedTopicController) Look(s refusedTopicState, _ *Context) (refusedTopicState, error) {
	*c.acted = true
	return s, nil
}

// TestRefusedTopic: a topic that the app refuses is "Forbidden" for each kind of HTTP request,
// and the answer has no data. A fault of the check stays a fault of the server.
func TestRefusedTopic(t *testing.T) {
	refuse := func(string, string, *http.Request) (bool, error) { return false, nil }
	reason := func(string, string, *http.Request) (bool, error) {
		return false, fmt.Errorf("no member: %w", ErrTopicForbidden)
	}
	noDatabase := func(string, string, *http.Request) (bool, error) { return false, errors.New("no database") }
	broken := func(string, string, *http.Request) (bool, error) { panic("boom") }
	requests := map[string]func() *http.Request{
		"page load": func() *http.Request {
			r := httptest.NewRequest(http.MethodGet, "/", nil)
			r.Header.Set("Accept", "text/html")
			return r
		},
		"JSON": func() *http.Request {
			r := httptest.NewRequest(http.MethodGet, "/", nil)
			r.Header.Set("Accept", "application/json")
			return r
		},
		"form": func() *http.Request {
			r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("lvt-action=look"))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			return r
		},
		"action": func() *http.Request {
			r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"action":"look"}`))
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Accept", "application/json")
			return r
		},
	}
	for _, tc := range []struct {
		name   string
		acl    func(string, string, *http.Request) (bool, error)
		status int
		text   string
		errors int64
		log    string
	}{
		{"refused", refuse, http.StatusForbidden, "Forbidden\n", 0, "topic=room/1"},
		{"refused with a reason", reason, http.StatusForbidden, "Forbidden\n", 0, "no member"},
		{"no database", noDatabase, http.StatusInternalServerError, "Failed to initialize application state\n", 1, "no database"},
		{"broken check", broken, http.StatusInternalServerError, "Failed to initialize application state\n", 1, "Recovered from a panic"},
	} {
		for kind, request := range requests {
			t.Run(tc.name+"/"+kind, func(t *testing.T) {
				acted := false
				tmpl := Must(New("refused", WithParseText(`<p>{{.Secret}}</p>`), WithTopicACL(tc.acl)))
				h := tmpl.Handle(refusedTopicController{&acted}, AsState(&refusedTopicState{}))
				log := captureSlog(t)
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, request())
				if rec.Code != tc.status || rec.Body.String() != tc.text {
					t.Errorf("answer %d %q, want %d %q", rec.Code, rec.Body, tc.status, tc.text)
				}
				if acted {
					t.Error("the action ran")
				}
				if got := observe.NewPrometheusExporter(h.(*liveHandler).metrics, nil).Snapshot().ErrorsEncountered; got != tc.errors {
					t.Errorf("errors counted %d, want %d", got, tc.errors)
				}
				if text := log.String(); !strings.Contains(text, tc.log) || tc.errors == 0 && strings.Contains(text, "Mount failed") {
					t.Errorf("the log needs %q, and \"Mount failed\" only for a fault:\n%s", tc.log, text)
				}
			})
		}
	}
}
