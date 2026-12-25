// Package routers tests a live page behind different routers. It is a module of
// its own, so that core does not depend on them.
package routers

import (
	"context"
	"net/http"
	"net/url"
	"sync"
	"testing"

	"ganigeorgiev.com/pocketbase/pocketbase/apis"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tests"
	"github.com/go-chi/chi/v5"
)

// router serves page at /rooms/{room}, as an app with this router does.
type router struct {
	name  string
	serve func(t *testing.T, page http.Handler) http.Handler
	// rooms reads the room in each way that the context of a request gives. A
	// missing room is "".
	rooms func(ctx context.Context) map[string]string
}

var routers = []router{
	{"net/http", serveStd, stdRooms},
	{"chi", serveChi, chiRooms},
	{"PocketBase", servePocketBase, pocketBaseRooms},
	{"memory used again", serveReuse, reuseRooms},
}

type roomKey struct{}

func serveStd(_ *testing.T, page http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /rooms/{room}", func(w http.ResponseWriter, r *http.Request) {
		page.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), roomKey{}, r.PathValue("room"))))
	})
	return mux
}

func stdRooms(ctx context.Context) map[string]string {
	room, _ := ctx.Value(roomKey{}).(string)
	return map[string]string{"value of a middleware": room}
}

func serveChi(_ *testing.T, page http.Handler) http.Handler {
	r := chi.NewRouter()
	r.Method(http.MethodGet, "/rooms/{room}", page)
	return r
}

func chiRooms(ctx context.Context) map[string]string {
	return map[string]string{"chi.URLParamFromCtx": chi.URLParamFromCtx(ctx, "room")}
}

type eventKey struct{}

func servePocketBase(t *testing.T, page http.Handler) http.Handler {
	t.Helper()
	app, err := tests.NewTestApp()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Cleanup)
	r, err := apis.NewRouter(app)
	if err != nil {
		t.Fatal(err)
	}
	r.GET("/rooms/{room}", func(e *core.RequestEvent) error {
		e.Set("room", e.Request.PathValue("room"))
		page.ServeHTTP(e.Response, e.Request.WithContext(context.WithValue(e.Request.Context(), eventKey{}, e)))
		return nil
	})
	mux, err := r.BuildMux()
	if err != nil {
		t.Fatal(err)
	}
	return mux
}

func pocketBaseRooms(ctx context.Context) map[string]string {
	values := map[string]string{"event data": "", "event request": ""}
	if e, ok := ctx.Value(eventKey{}).(*core.RequestEvent); ok {
		values["event data"], _ = e.Get("room").(string)
		values["event request"] = e.Request.PathValue("room")
	}
	return values
}

// reuse is a router that uses all of its memory again: the context, the
// request with its URL and headers, and the values of the route. When the
// handler ends, it changes them at once, and the next request gets them. A
// sync.Pool does the same, but not each time.
type reuse struct {
	page http.Handler
	mu   sync.Mutex
	free []*reused
}

// reused is the memory of one request, and also its context.
type reused struct {
	context.Context
	request http.Request
	room    []byte
}

type reusedKey struct{}

func (m *reused) Value(key any) any {
	if key == (reusedKey{}) {
		return m
	}
	return m.Context.Value(key)
}

func (m *reused) fill(ctx context.Context, r *http.Request, room string) {
	header, url := m.request.Header, m.request.URL
	m.Context = ctx
	m.request = *r.WithContext(m)
	*url = *r.URL
	clear(header)
	for name, values := range r.Header {
		header[name] = append(header[name], values...)
	}
	m.request.Header, m.request.URL = header, url
	m.room = append(m.room[:0], room...)
	m.request.SetPathValue("room", room)
}

func serveReuse(_ *testing.T, page http.Handler) http.Handler {
	router := &reuse{page: page}
	mux := http.NewServeMux()
	mux.Handle("GET /rooms/{room}", router)
	return mux
}

func (router *reuse) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	m := router.take()
	m.fill(r.Context(), r, r.PathValue("room"))
	defer router.give(m)
	router.page.ServeHTTP(w, &m.request)
}

func (router *reuse) take() *reused {
	router.mu.Lock()
	defer router.mu.Unlock()
	if last := len(router.free) - 1; last >= 0 {
		m := router.free[last]
		router.free = router.free[:last]
		return m
	}
	return &reused{request: http.Request{Header: http.Header{}, URL: new(url.URL)}}
}

func (router *reuse) give(m *reused) {
	const room = "used-again"
	other, err := http.NewRequest(http.MethodGet, "/rooms/"+room, nil)
	if err != nil {
		panic(err)
	}
	other.Header.Set(roomHeader, room)
	m.fill(context.Background(), other, room)
	router.mu.Lock()
	defer router.mu.Unlock()
	router.free = append(router.free, m)
}

func reuseRooms(ctx context.Context) map[string]string {
	values := map[string]string{"route": "", "request": ""}
	if m, ok := ctx.Value(reusedKey{}).(*reused); ok {
		values["route"], values["request"] = string(m.room), m.request.PathValue("room")
	}
	return values
}
