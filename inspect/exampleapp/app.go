// Package exampleapp is the to-do list that the inspect tool records. Its
// five updates are the example data of the tool, so the template, the first
// state and the actions must stay as they are: a change here changes every
// recorded frame.
package exampleapp

import (
	"net/http"
	"sort"
	"testing/fstest"

	lt "github.com/livetemplate/livetemplate"
)

// Template is the page of the example app. It is a Go string so that the
// recorder can run it through html/template too, and the inspect page can
// show it as the source of the five updates.
const Template = `<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><title>Todos</title></head><body><h1>{{.Title}}</h1><p>{{len .Todos}} to do</p><ul>{{range .Todos}}<li data-key="{{.ID}}" data-id="{{.ID}}" lvt-on:click="toggle">{{.Text}}{{if .Done}} (done){{end}}</li>{{else}}<li class="empty">Nothing to do</li>{{end}}</ul><form name="add"><input name="text"><button>Add</button></form><button name="tidy">Clear done and sort</button><button name="clear">Remove all</button><script src="/client.js"></script></body></html>
`

type Todo struct {
	ID   int
	Text string
	Done bool
}

type State struct {
	Title string
	Todos []Todo
	Next  int
}

// Initial is the state of the first page.
func Initial() State {
	return State{Title: "Today", Next: 2, Todos: []Todo{{1, "Write docs", false}, {2, "Review PR", false}}}
}

// Controller runs the four actions of the app. OnState, when set, gets the
// state that each action returns. The recorder uses it to see the state,
// until the record of an update carries the state itself. Each action makes
// a new Todos slice, so the caller can keep the value. The caller does its
// own locking.
type Controller struct {
	OnState func(State)
}

func (c *Controller) done(s State) State {
	if c.OnState != nil {
		c.OnState(s)
	}
	return s
}

func (c *Controller) Add(s State, ctx *lt.Context) (State, error) {
	s.Next++
	s.Todos = append(append([]Todo(nil), s.Todos...), Todo{ID: s.Next, Text: ctx.GetString("text")})
	return c.done(s), nil
}

func (c *Controller) Toggle(s State, ctx *lt.Context) (State, error) {
	id := ctx.GetInt("id")
	todos := append([]Todo(nil), s.Todos...)
	for i := range todos {
		if todos[i].ID == id {
			todos[i].Done = !todos[i].Done
		}
	}
	s.Todos = todos
	return c.done(s), nil
}

func (c *Controller) Tidy(s State, _ *lt.Context) (State, error) {
	var todos []Todo
	for _, t := range s.Todos {
		if !t.Done {
			todos = append(todos, t)
		}
	}
	sort.Slice(todos, func(i, j int) bool { return todos[i].Text < todos[j].Text })
	s.Todos = todos
	return c.done(s), nil
}

func (c *Controller) Clear(s State, _ *lt.Context) (State, error) {
	s.Todos = nil
	return c.done(s), nil
}

// New parses Template into a live template.
func New(opts ...lt.Option) (*lt.Template, error) {
	fsys := fstest.MapFS{"page.tmpl": {Data: []byte(Template)}}
	return lt.New("page", append([]lt.Option{lt.WithParseFS(fsys, "page.tmpl")}, opts...)...)
}

// Handler serves the app at "/" and the client at "/client.js". With no
// bundle, "/client.js" redirects to the pinned client on the CDN.
func Handler(ctrl *Controller, clientBundle []byte, opts ...lt.Option) (http.Handler, error) {
	tmpl, err := New(opts...)
	if err != nil {
		return nil, err
	}
	initial := Initial()
	mux := http.NewServeMux()
	mux.HandleFunc("/client.js", func(w http.ResponseWriter, r *http.Request) {
		if clientBundle == nil {
			http.Redirect(w, r, lt.ClientScriptURL, http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = w.Write(clientBundle)
	})
	mux.Handle("/", tmpl.Handle(ctrl, lt.AsState(&initial)))
	return mux, nil
}
