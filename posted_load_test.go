package livetemplate

import (
	"cmp"
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"
)

// loadingController loads its rows only in some kinds of Mount.
type loadingController struct {
	guard string
	rows  atomic.Int32
}

type loadingState struct {
	Rows string
	Kept string `lvt:"persist"`
	Told string
}

func (c *loadingController) Mount(s loadingState, ctx *Context) (loadingState, error) {
	if map[string]bool{
		"IsInitialMount": ctx.IsInitialMount(),
		"IsNewConnect":   ctx.IsNewConnect(),
		"not reconnect":  !ctx.IsReconnect(),
		"no action":      ctx.Action() == "",
	}[c.guard] {
		s.Rows = fmt.Sprintf("rows-%d", c.rows.Load())
		s.Kept = fmt.Sprintf("kept-%d", c.rows.Load())
	}
	return s, ctx.Subscribe("tab-" + cmp.Or(ctx.GetString("tab"), "one"))
}

func (c *loadingController) Save(s loadingState, ctx *Context) (loadingState, error) {
	c.rows.Add(1)
	return s, ctx.Redirect(ctx.GetString("to"), http.StatusSeeOther)
}

func (c *loadingController) Told(s loadingState, ctx *Context) (loadingState, error) {
	s.Told += "by-" + ctx.GetString("by")
	return s, nil
}

// After a redirect to its own page, the page shows what a new load of it shows.
func TestPostedToOwnPageAsLoaded(t *testing.T) {
	for _, guard := range []string{"IsInitialMount", "IsNewConnect", "not reconnect", "no action"} {
		for _, to := range []string{"/", "/?tab=two"} {
			t.Run(guard+" "+to, func(t *testing.T) {
				t.Chdir(t.TempDir())
				c := &loadingController{guard: guard}
				srv, _, h := setupTopicServerH(t, c, AsState(&loadingState{}), `<p>{{.Rows}}</p><p>{{.Kept}}</p><p>{{.Told}}</p>`,
					WithOpenTopics(), WithAuthenticator(headerGroupAuth{}), WithUpload("doc", UploadConfig{MaxFileSize: 100_000}))
				p := loadPageOf(t, srv, "/", "g1")
				ws := p.connect(t, "/")
				wantStatus(t, "the file", p.saveTo(t, 1, to), http.StatusNoContent)
				tree := ws.update(t)["tree"].(map[string]any)
				loaded := loadPageOf(t, srv, to, "g1").connect(t, to).first["tree"].(map[string]any)
				for _, slot := range []string{"0", "1"} {
					if got, want := fmt.Sprint(tree[slot]), fmt.Sprint(loaded[slot]); got != want {
						t.Errorf("slot %s shows %q, and a new load shows %q", slot, got, want)
					}
				}
				if to == "/" {
					return
				}
				if err := h.Publish("tab-two", "told", map[string]any{"by": "two"}); err != nil {
					t.Fatal(err)
				}
				wantIn(t, "a push for the new query", asText(ws.update(t)), "by-two")
			})
		}
	}
}

// An app that counts its connections gets a real load, and so a new WebSocket.
type connectController struct{ loadingController }

func (c *connectController) OnConnect(s loadingState, _ *Context) (loadingState, error) {
	return s, nil
}

func TestPostedToOwnPageOfOnConnect(t *testing.T) {
	t.Chdir(t.TempDir())
	srv, _, _ := setupTopicServerH(t, &connectController{}, AsState(&loadingState{}), `<p>{{.Rows}}</p>`,
		WithOpenTopics(), WithAuthenticator(headerGroupAuth{}), WithUpload("doc", UploadConfig{MaxFileSize: 100_000}))
	p := loadPageOf(t, srv, "/", "g1")
	p.connect(t, "/")
	wantStatus(t, "the file", p.saveTo(t, 1, "/"), http.StatusSeeOther)
}
