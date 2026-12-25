package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"

	"github.com/livetemplate/livetemplate"
)

const boardPage = `<!DOCTYPE html>
<html><head><title>{{.Title}}</title></head><body>
<h1>{{.Title}}</h1>
<table><tbody>
{{range .Rows}}<tr data-key="{{.ID}}"><td>{{.Name}}</td><td>{{.Team}}</td><td>{{.Score}}</td></tr>
{{end}}</tbody></table>
<ul>{{range .Log}}<li data-key="{{.}}">{{.}}</li>{{end}}</ul>
{{if .lvt.Pending}}<p>Loading</p>{{end}}
</body></html>`

type row struct {
	ID, Name, Team string
	Score          int
}

type State struct {
	Title string
	Rows  []row
	Log   []string
}

// rows makes the 20 rows of update n. Each update changes other rows.
func rows(n int) []row {
	r := make([]row, 20)
	for i := range r {
		r[i] = row{fmt.Sprintf("player-%03d", i), fmt.Sprintf("Player number %d", i), fmt.Sprintf("Team %d", i%4), i * 10}
	}
	r[n%len(r)].Score += n
	return r
}

type Board struct {
	streams     bool
	scores, log *feed
}

func (b *Board) Mount(s State, ctx *livetemplate.Context) (State, error) {
	s.Title, s.Rows = "Board", rows(0)
	if !b.streams {
		return s, ctx.Err()
	}
	livetemplate.Stream(ctx, "scores", b.scores.subscribe, func(s State, n int) (State, error) {
		s.Rows = rows(n)
		return s, nil
	})
	livetemplate.Stream(ctx, "log", b.log.subscribe, func(s State, n int) (State, error) {
		s.Log = []string{strconv.Itoa(n)}
		return s, nil
	})
	return s, ctx.Err()
}

func (b *Board) Score(s State, ctx *livetemplate.Context) (State, error) {
	var in struct{ N int }
	if err := ctx.Bind(&in); err != nil {
		return s, err
	}
	s.Rows = rows(in.N)
	return s, nil
}

// feed is a source of events for streams.
type feed struct {
	mu   sync.Mutex
	subs map[chan int]bool
}

func newFeed() *feed { return &feed{subs: map[chan int]bool{}} }

func (f *feed) subscribe(ctx context.Context) (<-chan int, error) {
	c := make(chan int, 1)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.subs[c] = true
	context.AfterFunc(ctx, func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		delete(f.subs, c)
	})
	return c, nil
}

func (f *feed) publish(n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for c := range f.subs {
		c <- n
	}
}

func (f *feed) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.subs)
}

type memory struct{ Goroutines, Heap, Stack, RSS int64 }

func memoryNow() (memory, error) {
	// One collection halves a stack at most once, and frees a pool only in the
	// second one.
	for range 4 {
		runtime.GC()
	}
	debug.FreeOSMemory()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	statm, err := os.ReadFile("/proc/self/statm")
	if err != nil {
		return memory{}, err
	}
	pages, err := strconv.ParseInt(strings.Fields(string(statm))[1], 10, 64)
	if err != nil {
		return memory{}, err
	}
	return memory{int64(runtime.NumGoroutine()), int64(m.HeapAlloc), int64(m.StackInuse), pages * int64(os.Getpagesize())}, nil
}

// serve runs the server and writes its address to the standard output.
func serve(streams bool) error {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})))
	tmpl, err := livetemplate.New("board", livetemplate.WithParseText(boardPage))
	if err != nil {
		return err
	}
	b := &Board{streams, newFeed(), newFeed()}
	mux := http.NewServeMux()
	mux.Handle("/", tmpl.Handle(b, livetemplate.AsState(&State{})))
	mux.HandleFunc("/memory", func(w http.ResponseWriter, _ *http.Request) {
		m, err := memoryNow()
		answer(w, m, err)
	})
	mux.HandleFunc("/streams", func(w http.ResponseWriter, _ *http.Request) { answer(w, b.scores.count()+b.log.count(), nil) })
	mux.HandleFunc("/publish", func(w http.ResponseWriter, r *http.Request) {
		n, err := strconv.Atoi(r.URL.Query().Get("n"))
		if err == nil {
			b.scores.publish(n)
		}
		answer(w, n, err)
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	fmt.Println(ln.Addr())

	srv := &http.Server{Handler: mux}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	_, err = io.Copy(io.Discard, os.Stdin)
	err = errors.Join(err, srv.Close())
	if e := <-served; !errors.Is(e, http.ErrServerClosed) {
		err = errors.Join(err, e)
	}
	return err
}

func answer(w http.ResponseWriter, v any, err error) {
	if err == nil {
		err = json.NewEncoder(w).Encode(v)
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}
