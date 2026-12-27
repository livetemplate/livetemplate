package livetemplate

import (
	"fmt"
	"slices"
	"sync"
	"testing"

	"github.com/redis/go-redis/v9"
)

// orderState has fields that belong together: Selected is a place in Items, and Total is their
// price. Saved is one value for all tabs.
type orderState struct {
	Items    []string `lvt:"persist"`
	Selected int      `lvt:"persist"`
	Total    int      `lvt:"persist"`
	Saved    int      `lvt:"persist,sync"`
}

type orderController struct{}

func (orderController) Add(s orderState, ctx *Context) (orderState, error) {
	s.Items = append(slices.Clone(s.Items), ctx.GetString("name"))
	s.Total += 10
	return s, nil
}

func (orderController) RemoveLast(s orderState, _ *Context) (orderState, error) {
	s.Items = slices.Clone(s.Items[:len(s.Items)-1])
	s.Selected, s.Total = 0, s.Total-10
	return s, nil
}

func (orderController) Select(s orderState, ctx *Context) (orderState, error) {
	s.Selected = ctx.GetInt("i")
	return s, nil
}

func (orderController) Save(s orderState, _ *Context) (orderState, error) {
	s.Saved++
	return s, nil
}

// fits says if the fields are of one tab.
func (s orderState) fits() bool {
	return s.Total == 10*len(s.Items) && (s.Selected == 0 || s.Selected < len(s.Items))
}

const orderPage = `<p>{{len .Items}} items, total {{.Total}}, saved {{.Saved}}{{if .Items}}, selected {{index .Items .Selected}}{{end}}</p>`

// Two tabs change different fields that belong together. A reload shows the ones of the tab
// that saved last, as in v0.39.12, and no mix of the two.
func TestStoredFields_OfOneTab(t *testing.T) {
	withEachStore(t, func(t *testing.T, store SessionStore) {
		srv, _, _ := setupTopicServerH(t, orderController{}, AsState(&orderState{}), orderPage, WithAuthenticator(headerGroupAuth{}), WithSessionStore(store))
		one := openTab(t, srv, "/", "g1")
		for _, name := range []string{"a", "b", "c"} {
			one.do(t, "add", "name", name)
		}
		two := openTab(t, srv, "/", "g1")
		two.do(t, "removeLast", "", nil)
		wantPage(t, openPage(t, srv.URL), "2 items, total 20, saved 0, selected a")
		one.do(t, "select", "i", 2)
		wantPage(t, openPage(t, srv.URL), "3 items, total 30, saved 0, selected c")

		// The value of all tabs stays, also if the message to a tab is still on its way.
		two.do(t, "save", "", nil)
		one.next(t, "the sync")
		one.do(t, "select", "i", 1)
		wantPage(t, openPage(t, srv.URL), "3 items, total 30, saved 1, selected b")
		two.do(t, "add", "name", "d")
		wantPage(t, openPage(t, srv.URL), "3 items, total 30, saved 1, selected a")
	})
}

// Saves of several tabs and servers at the same moment also do not mix the fields of two tabs.
func TestStoredFields_OfOneTabAtTheSameTime(t *testing.T) {
	first, mr := newRedisStore(t)
	second := redisStoreWith(t, redis.NewClient(&redis.Options{Addr: mr.Addr()}))
	for name, stores := range map[string][2]SessionStore{
		"memory":      {NewMemorySessionStore()},
		"two servers": {first, second},
	} {
		t.Run(name, func(t *testing.T) {
			var tabs []*connState
			var handlers []*liveHandler
			for i := range 4 {
				store := stores[i%2]
				if store == nil {
					store = stores[0]
				}
				_, _, handler := setupTopicServerH(t, orderController{}, AsState(&orderState{}), orderPage, WithAuthenticator(headerGroupAuth{}), WithSessionStore(store))
				h := handler.(*liveHandler)
				state, known, ok, err := h.loadPage(t.Context(), "g1", pageID("test", "", "/"), "", readByPage)
				if err == nil && !ok {
					state, err = h.freshState("g1", &known)
				}
				if err != nil {
					t.Fatal(err)
				}
				tabs, handlers = append(tabs, &connState{groupID: "g1", state: state, known: known}), append(handlers, h)
			}
			read := func() orderState {
				state, _, ok, err := handlers[0].loadPage(t.Context(), "g1", pageID("test", "", "/"), "", readByPage)
				if err != nil || !ok {
					t.Fatalf("no stored fields: %v", err)
				}
				return state.(orderState)
			}
			var wait sync.WaitGroup
			for i, tab := range tabs {
				wait.Go(func() {
					for n := range 40 {
						s := tab.state.(orderState)
						if (n+i)%3 == 0 && len(s.Items) > 1 { // an empty state removes all fields
							s, _ = orderController{}.RemoveLast(s, nil)
						} else {
							s.Items, s.Total = append(slices.Clone(s.Items), fmt.Sprint(i)), s.Total+10
							s.Selected = len(s.Items) - 1
						}
						if i == 0 {
							s.Saved = n + 1
						}
						before := tab.state
						tab.state = s
						if !handlers[i].saveFields(t.Context(), tab, before) {
							t.Error("the save failed")
						}
						if got := read(); !got.fits() {
							t.Errorf("a mix of two tabs: %+v", got)
						}
					}
				})
			}
			wait.Wait()
			if got := read(); got.Saved != 40 {
				t.Errorf("a different tab wrote the old value back: %+v", got)
			}
		})
	}
}
