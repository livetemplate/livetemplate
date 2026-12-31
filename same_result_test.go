package livetemplate

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

type sameApp struct{}

type sameState struct{ Text string }

const sameResultPage = `<form name="check"><input name="title" required minlength="3"></form><p>{{.Text}}</p><p>{{.lvt.Error "title"}}{{.lvt.Error "_general"}}</p>`

func (sameApp) Works(s sameState, _ *Context) (sameState, error) {
	s.Text = "worked"
	return s, nil
}

func (sameApp) Check(s sameState, ctx *Context) (sameState, error) { return s, ctx.ValidateForm() }

func (sameApp) OneField(s sameState, _ *Context) (sameState, error) {
	return s, NewFieldError("title", errors.New("taken"))
}

func (sameApp) TwoFields(s sameState, _ *Context) (sameState, error) {
	return s, MultiError{NewFieldError("title", errors.New("taken")), NewFieldError("day", errors.New("gone"))}
}

func (sameApp) General(s sameState, _ *Context) (sameState, error) {
	return s, errors.New("the bank is closed")
}

func (sameApp) Panics(sameState, *Context) (sameState, error) { panic("boom") }

func (sameApp) Late(s sameState, ctx *Context) (sameState, error) {
	Async(ctx, func(context.Context) (string, error) { return "late", nil }, func(s sameState, text string, _ error) (sameState, error) {
		s.Text = text
		return s, errors.New("the result failed")
	})
	return s, nil
}

func (sameApp) Forbidden(s sameState, _ *Context) (sameState, error) { return s, nil }

func (sameApp) Hidden(s sameState, _ *Context) (sameState, error) { return s, nil }

// Each action gives the same success and the same errors over a WebSocket and over HTTP. Only a
// guard with ErrNotFound differs: over HTTP, its status is 404.
func TestSameResultOnBothTransports(t *testing.T) {
	quietLogs(t)
	guard := func(ctx *Context) error {
		switch ctx.Action() {
		case "forbidden":
			return errors.New("not for you")
		case "hidden":
			return ErrNotFound
		}
		return nil
	}
	tmpl := Must(New("test", WithParseText(sameResultPage), WithAuthenticator(headerGroupAuth{})))
	h := tmpl.Handle(sameApp{}, AsState(&sameState{}), WithActionGuard(guard))
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	ws, plain := openTab(t, srv, "/", "g1"), openPlainTab(t, h, "g2")
	for _, test := range []struct {
		action  string
		data    map[string]any
		success bool
		errors  map[string]any
	}{
		{action: "works", success: true},
		{action: "check", data: map[string]any{"title": "ab"}, errors: map[string]any{"title": "title must be at least 3 characters"}},
		{action: "check", data: map[string]any{"title": "abc"}, success: true},
		{action: "oneField", errors: map[string]any{"title": "taken"}},
		{action: "twoFields", errors: map[string]any{"title": "taken", "day": "gone"}},
		{action: "general", errors: map[string]any{"_general": "the bank is closed"}},
		{action: "panics", errors: map[string]any{"_general": panicText}},
		{action: "nosuch", errors: map[string]any{"_general": errNoAction.Error()}},
		{action: "forbidden", errors: map[string]any{"_general": "not for you"}},
		{action: "late", success: true},
		{action: "works", success: true}, // the errors from before are gone
	} {
		if test.errors == nil {
			test.errors = map[string]any{}
		}
		ws.send(t, test.action, test.data)
		for transport, message := range map[string]map[string]any{"WebSocket": ws.next(t, test.action), "HTTP": plain.act(test.action, test.data)} {
			meta, _ := message["meta"].(map[string]any)
			if meta["success"] != test.success || !reflect.DeepEqual(meta["errors"], test.errors) {
				t.Errorf("%s over %s: %v, want success %v and the errors %v", test.action, transport, meta, test.success, test.errors)
			}
		}
		if test.action == "late" {
			ws.next(t, "the result")
			plain.wants("the result", "the result failed")
		}
	}
	ws.send(t, "hidden", nil)
	meta, _ := ws.next(t, "hidden")["meta"].(map[string]any)
	if meta["success"] != false || !reflect.DeepEqual(meta["errors"], map[string]any{"_general": ErrNotFound.Error()}) {
		t.Errorf("hidden over a WebSocket: %v", meta)
	}
	if w := plain.do(plain.request("hidden", nil), "application/json"); w.Code != http.StatusNotFound {
		t.Errorf("hidden over HTTP: status %d", w.Code)
	}
}
