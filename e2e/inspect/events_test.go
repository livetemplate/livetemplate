package inspect

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
	lt "github.com/livetemplate/livetemplate"
)

type clickState struct {
	Open int        `lvt:"persist"`
	Rows []clickRow `lvt:"persist"`
}

type clickRow struct {
	ID int
	N  int
}

// clickCtrl notes each action with its data.
type clickCtrl struct {
	mu    sync.Mutex
	calls []string
}

func (c *clickCtrl) note(name string, ctx *lt.Context) {
	data := map[string]any{}
	_ = ctx.Bind(&data)
	text, _ := json.Marshal(data)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls = append(c.calls, name+string(text))
}

func (c *clickCtrl) take() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	calls := c.calls
	c.calls = nil
	return calls
}

func (c *clickCtrl) Mount(s clickState, _ *lt.Context) (clickState, error) {
	if s.Rows == nil {
		s = clickState{Open: 1, Rows: []clickRow{{ID: 1}, {ID: 2}, {ID: 3}}}
	}
	return s, nil
}

func (c *clickCtrl) did(name string, s clickState, ctx *lt.Context) (clickState, error) {
	c.note(name, ctx)
	return s, nil
}

func (c *clickCtrl) Row(s clickState, ctx *lt.Context) (clickState, error) {
	return c.did("row", s, ctx)
}
func (c *clickCtrl) Delete(s clickState, ctx *lt.Context) (clickState, error) {
	return c.did("delete", s, ctx)
}
func (c *clickCtrl) Toggle(s clickState, ctx *lt.Context) (clickState, error) {
	return c.did("toggle", s, ctx)
}
func (c *clickCtrl) Edit(s clickState, ctx *lt.Context) (clickState, error) {
	return c.did("edit", s, ctx)
}
func (c *clickCtrl) Save(s clickState, ctx *lt.Context) (clickState, error) {
	return c.did("save", s, ctx)
}
func (c *clickCtrl) Preview(s clickState, ctx *lt.Context) (clickState, error) {
	return c.did("preview", s, ctx)
}
func (c *clickCtrl) Slide(s clickState, ctx *lt.Context) (clickState, error) {
	return c.did("slide", s, ctx)
}
func (c *clickCtrl) Tag(s clickState, ctx *lt.Context) (clickState, error) {
	return c.did("tag", s, ctx)
}
func (c *clickCtrl) Remove(s clickState, ctx *lt.Context) (clickState, error) {
	return c.did("remove", s, ctx)
}
func (c *clickCtrl) Write(s clickState, ctx *lt.Context) (clickState, error) {
	return c.did("write", s, ctx)
}

func (c *clickCtrl) Next(s clickState, ctx *lt.Context) (clickState, error) {
	s.Open++
	return c.did("next", s, ctx)
}

// More changes the row 2 and adds the row 4.
func (c *clickCtrl) More(s clickState, _ *lt.Context) (clickState, error) {
	s.Rows = append(slices.Clone(s.Rows), clickRow{ID: 4})
	s.Rows[1].N++
	return s, nil
}

const clickPage = `<!DOCTYPE html><html><head><title>C</title></head><body>
<ul><li lvt-on:click="row" data-id="0123"><span id="row">text</span> <button name="delete" value="61977923">x</button>
<label id="label"><input type="checkbox" value="7" name="done" lvt-on:change="toggle"> done</label> <b lvt-on:dblclick="edit">two</b></li></ul>
<form name="save"><input name="title"><button lvt-on:click="preview">Preview</button><button id="save">Save</button></form>
<form method="get" action="/search"><input name="q" value="a b"><button id="search">Search</button></form>
<input type="range" name="level" min="0" max="100" value="0" style="width:200px" lvt-on:input="slide" lvt-mod:throttle="300">
<select multiple name="tags" lvt-on:change="tag"><option>a</option><option>b</option><option>c</option></select>
<form name="remove"><input type="checkbox" name="ids" value="a1b2"><button id="remove">Delete selected</button></form>
<form data-key="{{.Open}}"><input type="hidden" name="id" value="{{.Open}}"><input name="note" value="note {{.Open}}" lvt-on:input="write" lvt-mod:debounce="400"></form>
<button name="next">Next</button> <button name="more">More</button>
{{range .Rows}}<p data-key="{{.ID}}" id="hl{{.ID}}" lvt-fx:highlight="flash">{{.N}}</p>{{end}}
<div lvt-focus-trap><button id="out">o</button><div lvt-focus-trap><button id="in">i</button><button id="end">e</button></div></div>
<script>
window.flashed = [];
new MutationObserver(all => all.forEach(({target: el}) => { if (el.id.startsWith("hl") && el.style.backgroundColor && !flashed.includes(el.id)) flashed.push(el.id) })).observe(document.body, {subtree: true, attributes: true, childList: true, attributeFilter: ["style"]});
</script>
<script src="/client.js"></script></body></html>`

// TestClickInChrome has each row of "What the user sees" in docs/plans/update-flow/m5e.md.
func TestClickInChrome(t *testing.T) {
	bundle := clientBundle(t)
	for name, opts := range map[string][]lt.Option{"WebSocket": nil, "HTTP": {lt.WithWebSocketDisabled()}} {
		t.Run(name, func(t *testing.T) {
			ctx, _ := startTab(t, func() string { return "the server runs in the test" })
			ctrl := &clickCtrl{}
			url := serveApp(t, bundle, clickPage, ctrl, &clickState{}, opts...)
			run := func(actions ...chromedp.Action) {
				t.Helper()
				if err := chromedp.Run(ctx, actions...); err != nil {
					t.Fatal(err)
				}
			}
			load := func() {
				t.Helper()
				run(chromedp.Navigate(url), chromedp.WaitVisible("#row"))
				waitFor(t, ctx, "the client", `!!window.liveTemplateClient&&liveTemplateClient.isReady()`)
				ctrl.take()
			}
			// It waits a little longer than the longest pause on the page, so an action too many is there too.
			// Over HTTP, two requests at the same time have no sequence until M5e Phase F, which needs the line of requests of M5d.
			calls := func(what string, want ...string) {
				t.Helper()
				time.Sleep(700 * time.Millisecond)
				got := ctrl.take()
				if name == "HTTP" {
					slices.Sort(got)
					slices.Sort(want)
				}
				if !slices.Equal(got, want) {
					t.Errorf("%s: the server got %q, want %q", what, got, want)
				}
			}
			key := func(kind input.KeyType, repeat bool, code int64) chromedp.Action {
				e := input.DispatchKeyEvent(kind).WithKey("Enter").WithCode("Enter").WithWindowsVirtualKeyCode(code).WithAutoRepeat(repeat)
				if kind == input.KeyDown && code == 13 {
					e = e.WithText("\r")
				}
				return e
			}
			load()

			run(chromedp.Click("#row"))
			calls("a click on the row", `row{"id":"0123"}`)
			run(chromedp.Click("button[name=delete]"))
			calls("Delete in the row", `delete{"value":"61977923"}`)
			run(chromedp.Click("#label", chromedp.ByQuery))
			calls("the label of a checkbox in the row", `toggle{"done":"7"}`)
			run(chromedp.Click("li b"), chromedp.DoubleClick("li b")) // DoubleClick makes only the second click
			calls("a double click", `row{"id":"0123"}`, `row{"id":"0123"}`, `edit{}`)

			run(chromedp.SendKeys("[name=title]", "ab"))
			run(key(input.KeyRawDown, false, 229), key(input.KeyUp, false, 229))
			calls("Enter for a character that the user composes")
			run(key(input.KeyDown, false, 13), key(input.KeyDown, true, 13), key(input.KeyDown, true, 13), key(input.KeyUp, false, 13))
			calls("a held Enter, with Preview as the first button", `save{"title":"ab"}`)
			run(chromedp.Click("[name=save] button"))
			calls("Preview", `preview{}`)

			at := eval[[]float64](t, ctx, `(() => { const r = document.querySelector("[type=range]").getBoundingClientRect(); return [r.x, r.y + r.height / 2] })()`)
			run(chromedp.MouseEvent(input.MousePressed, at[0]+10, at[1], chromedp.ButtonLeft))
			for x := 30.0; x <= 180; x += 30 {
				run(chromedp.MouseEvent(input.MouseMoved, at[0]+x, at[1], chromedp.ButtonLeft))
			}
			run(chromedp.MouseEvent(input.MouseReleased, at[0]+180, at[1], chromedp.ButtonLeft))
			time.Sleep(700 * time.Millisecond)
			last := fmt.Sprintf(`slide{"level":"%s"}`, eval[string](t, ctx, `document.querySelector("[type=range]").value`))
			if got := ctrl.take(); len(got) == 0 || got[len(got)-1] != last {
				t.Errorf("a slider: the server got %q, and the slider shows %s", got, last)
			}

			run(chromedp.Evaluate(`{ const s = document.querySelector("select"); s.options[0].selected = s.options[2].selected = true; s.dispatchEvent(new Event("change", {bubbles: true})) }`, nil))
			calls("two entries of a select", `tag{"tags":["a","c"]}`)
			run(chromedp.Click("[name=ids]"), chromedp.Click("#remove"))
			calls("the only row of a table", `remove{"ids":"a1b2"}`)

			run(chromedp.Focus("#end"), chromedp.KeyEvent(kb.Tab))
			if got := eval[string](t, ctx, `document.activeElement.id`); got != "in" {
				t.Errorf("Tab in the inner focus trap goes to %q", got)
			}
			if got := eval[[]string](t, ctx, `flashed`); len(got) != 0 {
				t.Errorf("%v flashed without a change", got)
			}
			run(chromedp.Click("button[name=more]"))
			waitFor(t, ctx, "the row 4", `!!document.getElementById("hl4")`)
			time.Sleep(200 * time.Millisecond)
			if got := eval[[]string](t, ctx, `flashed.sort()`); !slices.Equal(got, []string{"hl2", "hl4"}) {
				t.Errorf("%v flashed, want the changed row and the new one", got)
			}

			run(chromedp.SendKeys("[name=note]", "mine"), chromedp.Click("button[name=next]"))
			calls("a click right after the typing", `write{"note":"minenote 1"}`, `next{}`)
			if got := eval[string](t, ctx, `document.querySelector("[name=note]").value`); got != "note 2" {
				t.Errorf("the next note shows %q", got)
			}

			run(chromedp.Click("#search"))
			waitFor(t, ctx, "the page of the search", `location.pathname+location.search==="/search?q=a+b"`)
			calls("a search form of plain HTML")
		})
	}
}

type leaveState struct{ Note, At string }

// leaveCtrl stores a note slowly, and notes what each new page shows.
type leaveCtrl struct {
	mu     sync.Mutex
	stored string
	shown  map[string]string
}

func (c *leaveCtrl) Mount(s leaveState, ctx *lt.Context) (leaveState, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s.Note = c.stored
	if at := ctx.GetString("at"); ctx.IsInitialMount() && at != "" {
		c.shown[at] = c.stored
	}
	return s, nil
}

func (c *leaveCtrl) Write(s leaveState, ctx *lt.Context) (leaveState, error) {
	time.Sleep(50 * time.Millisecond)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stored = ctx.GetString("note")
	s.Note = c.stored
	return s, nil
}

const leavePage = `<!DOCTYPE html><html><head><title>L</title></head><body>
<input name="note" value="{{.Note}}" lvt-on:input="write" lvt-mod:debounce="400">
<a id="in" href="#">in the page</a> <a id="load" lvt-nav:no-intercept href="#">a new load</a>
<script src="/client.js"></script></body></html>`

// TestSaveBeforeLink: the user types and clicks a link at once, and the next page shows the text.
func TestSaveBeforeLink(t *testing.T) {
	bundle := clientBundle(t)
	for name, opts := range map[string][]lt.Option{"WebSocket": nil, "HTTP": {lt.WithWebSocketDisabled()}} {
		for _, link := range []string{"in", "load"} {
			for _, by := range []string{"mouse", "keyboard"} {
				t.Run(name+"/"+link+"/"+by, func(t *testing.T) {
					ctx, _ := startTab(t, func() string { return "the server runs in the test" })
					ctrl := &leaveCtrl{shown: map[string]string{}}
					run := func(actions ...chromedp.Action) {
						t.Helper()
						if err := chromedp.Run(ctx, actions...); err != nil {
							t.Fatal(err)
						}
					}
					run(chromedp.Navigate(serveApp(t, bundle, leavePage, ctrl, &leaveState{}, opts...)), chromedp.WaitVisible("input"))
					text, lost := "", 0
					for i := range 25 {
						waitFor(t, ctx, "the client", `!!window.liveTemplateClient&&liveTemplateClient.isReady()&&document.querySelector("input").value===`+quote(text))
						letter, at := string(rune('a'+i)), fmt.Sprintf("/n%d?at=%d", i, i)
						text += letter
						run(chromedp.Evaluate(fmt.Sprintf(`document.querySelector("#%s").href = %q; document.querySelector("input").focus(); document.querySelector("input").setSelectionRange(99, 99)`, link, at), nil), chromedp.KeyEvent(letter))
						if by == "mouse" {
							run(chromedp.Click("#" + link))
						} else {
							run(chromedp.KeyEvent(kb.Tab + strings.Repeat(kb.Tab, map[string]int{"in": 0, "load": 1}[link]) + kb.Enter))
						}
						waitFor(t, ctx, "the next page", `location.search==="?at=`+fmt.Sprint(i)+`"`)
						waitFor(t, ctx, "its request", `document.readyState==="complete"`)
						ctrl.mu.Lock()
						if ctrl.shown[fmt.Sprint(i)] != text {
							lost++
						}
						ctrl.mu.Unlock()
						waitFor(t, ctx, "the text", `document.querySelector("input")?.value===`+quote(text))
					}
					if lost > 0 {
						t.Errorf("%d of 25 pages came without the last letter", lost)
					}
				})
			}
		}
	}
}
