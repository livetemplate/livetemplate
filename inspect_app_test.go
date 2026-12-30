package livetemplate

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/livetemplate/livetemplate/inspect"
)

func appOf(t *testing.T, rec *inspect.Recorder) (a inspect.App) {
	t.Helper()
	w := httptest.NewRecorder()
	rec.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://localhost/app", nil))
	if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil {
		t.Fatalf("%v: %s", err, w.Body)
	}
	return a
}

type listedState struct{ N int }

type listedCtrl struct{}

func (listedCtrl) Mount(s listedState, _ *Context) (listedState, error) { return s, nil }
func (listedCtrl) AddItem(s listedState, _ *Context) (listedState, error) {
	s.N++
	return s, nil
}
func (listedCtrl) Save(s listedState, _ *Context) (listedState, error)   { return s, nil }
func (listedCtrl) Hidden(s listedState, _ *Context) (listedState, error) { return s, nil }
func (listedCtrl) Never(s listedState, _ *Context) (listedState, error)  { return s, nil }

// TestInspectActions: the tool lists each action once, with the guard of its handler, and
// says if the page of the browser offered it when it ran.
func TestInspectActions(t *testing.T) {
	const page = `<p>{{.N}}</p><button name="addItem">+</button><form name="save"><input name="x"></form>`
	for _, guard := range []bool{false, true} {
		rec := inspect.NewRecorder(inspect.Info{}, nil)
		var opts []HandleOption
		if guard {
			opts = append(opts, WithActionGuard(func(*Context) error { return nil }))
		}
		h := Must(New("listed", WithParseText(page), WithInspect(rec), WithAuthenticator(headerGroupAuth{}))).Handle(listedCtrl{}, AsState(&listedState{}), opts...)
		srv := httptest.NewServer(h)
		t.Cleanup(srv.Close)
		ran := func(want map[string][2]int) {
			t.Helper()
			var got []inspect.Action
			eventually(t, "the tool did not count the runs", func() bool {
				got = appOf(t, rec).Actions
				return !slices.ContainsFunc(got, func(a inspect.Action) bool { return a.Runs != want[a.Name][0] })
			})
			var names []string
			for _, a := range got {
				names = append(names, a.Name)
				if a.Guard != guard || a.NotOffered != want[a.Name][1] || a.Template != "listed" {
					t.Errorf("%+v, want guard %v and %d runs without the page", a, guard, want[a.Name][1])
				}
			}
			if !slices.Equal(names, []string{"add_item", "hidden", "never", "save"}) {
				t.Errorf("the list is %v", names)
			}
		}
		ran(nil)
		tb := openTab(t, srv, "/", "g1")
		for _, action := range []string{"addItem", "add_item", "save", "hidden", "unknown"} {
			tb.send(t, action, nil)
			tb.until(t, `"action":"`+action)
		}
		ran(map[string][2]int{"add_item": {2, 0}, "save": {1, 0}, "hidden": {1, 1}})

		// A form without JavaScript, from a page load.
		p := &browserPage{srv: srv, group: "g2"}
		p.do(t, http.MethodGet, "/", nil, http.Header{"Accept": {"text/html"}})
		p.post(t, "/", "hidden", "x", "y")
		ran(map[string][2]int{"add_item": {2, 0}, "save": {1, 0}, "hidden": {2, 2}})
	}
}

func TestOfferedActions(t *testing.T) {
	for page, want := range map[string][]string{
		`<button name="addItem">+</button>`:                                              {"add_item"},
		`<form><button>Go</button></form>`:                                               {"submit"},
		`<form lvt-form:action="send"></form>`:                                           {"send"},
		`<form method="POST"><input type="hidden" name="lvt-action" value="buy"></form>`: {"buy", "submit"},
		`<div lvt-on:click="open">x</div>`:                                               {"open"},
		`<textarea name="t"></textarea>`:                                                 {"change"},
		`<div lvt-scroll-sentinel></div>`:                                                {"load_more"},
		`<button type="button">x</button><p>add</p>`:                                     nil,
		`<button type="button" name="close">x</button>`:                                  {"close"},
		`<button type="reset" name="clear">x</button>`:                                   nil,
		`<input type="file" lvt-upload="avatar">`:                                        {"change", "upload_avatar_complete"},
	} {
		var got []string
		for name := range offeredActions(page, nil) {
			got = append(got, name)
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s offers %v, want %v", page, got, want)
		}
	}
}

type otherCtrl struct{}

func (otherCtrl) Save(s listedState, _ *Context) (listedState, error) { return s, nil }

// TestInspectActionsThatRan: an action that the guard refuses did not run, and two
// controllers of one template name count apart.
func TestInspectActionsThatRan(t *testing.T) {
	rec := inspect.NewRecorder(inspect.Info{}, nil)
	serve := func(ctrl any, opts ...HandleOption) *httptest.Server {
		h := Must(New("same", WithParseText(`<p>{{.N}}</p><button name="save">s</button>`), WithInspect(rec), WithAuthenticator(headerGroupAuth{}))).Handle(ctrl, AsState(&listedState{}), opts...)
		srv := httptest.NewServer(h)
		t.Cleanup(srv.Close)
		return srv
	}
	refusing := serve(listedCtrl{}, WithActionGuard(func(*Context) error { return errors.New("no") }))
	tb := openTab(t, refusing, "/", "g1")
	tb.send(t, "save", nil)
	tb.until(t, `"action":"save"`)
	(&browserPage{srv: refusing, group: "g2"}).post(t, "/", "save", "x", "y")
	tb = openTab(t, serve(otherCtrl{}), "/", "g3")
	tb.send(t, "save", nil)
	tb.until(t, `"action":"save"`)
	runs := func() (refused, other int) {
		for _, a := range appOf(t, rec).Actions {
			switch {
			case a.Name != "save":
			case a.Controller == "livetemplate.otherCtrl":
				other = a.Runs
			default:
				refused = a.Runs
			}
		}
		return refused, other
	}
	eventually(t, "the run is not counted", func() bool { _, other := runs(); return other > 0 })
	if refused, other := runs(); refused != 0 || other != 1 {
		t.Errorf("%d runs of the refused action, %d of the other", refused, other)
	}
}

type timedCtrl struct{ async bool }

func (c timedCtrl) Mount(s listedState, ctx *Context) (listedState, error) {
	slow := func() { time.Sleep(2 * inspect.SlowMount) }
	if !c.async {
		slow()
		return s, nil
	}
	Async(ctx, func(context.Context) (int, error) { slow(); return 1, nil }, func(s listedState, n int, err error) (listedState, error) {
		s.N = n
		return s, err
	})
	return s, nil
}

// TestInspectMount: a slow Mount has the mark. The same time in the work of Async gives none,
// also if the work is a part of Mount because no connection follows.
func TestInspectMount(t *testing.T) {
	t.Parallel()
	for _, async := range []bool{false, true} {
		rec := inspect.NewRecorder(inspect.Info{}, nil)
		h := Must(New("timed", WithParseText(`<p>{{.N}}</p>`), WithInspect(rec), WithAuthenticator(headerGroupAuth{}))).Handle(timedCtrl{async}, AsState(&listedState{}))
		srv := httptest.NewServer(h)
		t.Cleanup(srv.Close)
		(&browserPage{srv: srv, group: "g1"}).do(t, http.MethodGet, "/", nil, http.Header{"Accept": {"text/html"}})
		tb := openTab(t, srv, "/", "g2")
		tb.send(t, actionNavigate, nil)
		tb.until(t, `"action":"`+actionNavigate)
		var m []inspect.Mount
		eventually(t, "not all Mounts are there", func() bool { m = appOf(t, rec).Mounts; return len(m) == 1 && m[0].Runs == 3 })
		if m[0].Slow == async || m[0].Async != async || (m[0].Slowest >= 2*inspect.SlowMount) == async {
			t.Errorf("Async=%v: %+v", async, m[0])
		}
	}
}
