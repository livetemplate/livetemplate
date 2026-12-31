package livetemplate

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// away asks for all that a reply can have beside the update.
func (a *causeApp) away(s causeState, ctx *Context, how string) (causeState, error) {
	if a.pushes {
		ctx.Push("row", "pulse", map[string]int{"n": 1})
		ctx.Push("row", "stop", nil)
		if how != "away" {
			return s, errors.New("no")
		}
		return s, nil
	}
	err := ctx.Redirect("/last", http.StatusFound)
	err = errors.Join(err, ctx.Redirect("/next", http.StatusSeeOther)) // the last call wins
	ctx.SetFlash("note", "bye", FlashExpiry(5*time.Second))
	if how != "away" {
		return s, errors.New("no")
	}
	return change(s, "away"), err
}

func (a *causeApp) Away(s causeState, ctx *Context) (causeState, error) {
	return a.away(s, ctx, "away")
}

func (a *causeApp) AwayAndFail(s causeState, ctx *Context) (causeState, error) {
	return a.away(s, ctx, "away and fail")
}

func (a *causeApp) UploadAwayComplete(s causeState, ctx *Context) (causeState, error) {
	return a.away(s, ctx, "away")
}

func (a *causeApp) UploadFailComplete(s causeState, ctx *Context) (causeState, error) {
	return a.away(s, ctx, "away and fail")
}

func get(accept string) func(*causeBrowser) {
	return func(b *causeBrowser) { b.keep(b.request(http.MethodGet, "", "Accept", accept)) }
}

// connects opens the WebSocket of the page. Its messages come with those of the cause.
func connects(b *causeBrowser) {
	b.open("this")
	time.Sleep(10 * time.Second) // of the bubble: the server closes
	synctest.Wait()
	b.answers = b.sockets["this"].take()
}

// eachReply is the table "Contract" of docs/plans/update-flow/details/m5c.md: which causes can
// redirect. over "" is a cause that opens the WebSocket itself.
func eachReply() []replyCause {
	const (
		link   = `<a href="/next">See Other</a>.`
		note   = " lvt-flash=note=bye&note=5"
		cookie = "Cache-Control=no-store Content-Type=application/json "
		byHTTP = "200 " + cookie + "X-Lvt-Location=/next"
	)
	away, fails := "away", "away and fail"
	ofFile := []Option{WithUpload("away", UploadConfig{Mode: UploadModeDirect, External: uniqueAddress{}}), WithUpload("fail", UploadConfig{Mode: UploadModeDirect, External: uniqueAddress{}})}
	tabSync := onOther(action("sync"))
	return []replyCause{
		{name: "page load", over: "HTTP", worked: mounts(away, get("text/html")), failed: mounts(fails, get("text/html")),
			want: []string{link, "303 Content-Type=text/html; charset=utf-8 Location=/next" + note}, wantFailed: []string{link, "303 Content-Type=text/html; charset=utf-8 Location=/next" + note}},
		{name: "first tree", over: "HTTP", worked: mounts(away, get("application/json")), failed: mounts(fails, get("application/json")),
			want: []string{link, "303 Cache-Control=no-store Content-Type=text/html; charset=utf-8 Location=/next" + note}, wantFailed: []string{link, "303 Cache-Control=no-store Content-Type=text/html; charset=utf-8 Location=/next" + note}},
		{name: "new connection", over: "", worked: mounts(away, connects), failed: mounts(fails, connects),
			want: []string{"opens /next done replace" + note, "closed"}, wantFailed: []string{"opens /next replace" + note, "closed"}},
		{name: "Mount before an action", over: "form", worked: mounts(away, asForm("act")),
			want: []string{"", "303 Location=/next" + note}},
		{name: "Mount before an action", over: onItsSocket, worked: mounts(away, besideSocket(action("act"))),
			want: []string{"opens /next replace", byHTTP + note}},

		{cause: causeAction, name: "action", over: "socket", hears: `reply to "away" (n=7):`, hearsFailed: `reply to "awayAndFail" (n=7): {_general: no} general=no`, worked: onSocket(action("away")), failed: onSocket(action("awayAndFail")),
			want: []string{"opens /next (n=7) done" + note}, wantFailed: []string{"opens /next (n=7)" + note}},
		{cause: causeAction, name: "action", over: onItsSocket, hears: `reply to "away" (n=7):`, hearsFailed: `reply to "awayAndFail" (n=7): {_general: no} general=no`, worked: besideSocket(action("away")), failed: besideSocket(action("awayAndFail")),
			want: []string{"opens /next done", "200 " + cookie + "X-Lvt-Done=1 X-Lvt-Location=/next" + note}, wantFailed: []string{"opens /next", byHTTP + note}},
		{cause: causeAction, name: "action", over: "form", worked: asForm("away"), failed: asForm("awayAndFail"),
			want: []string{"", "303 Location=/next" + note}, wantFailed: []string{"", "303 Location=/next" + note}},
		{cause: causeAction, name: "guard", over: "socket", hearsFailed: `reply to "act" (n=7): {_general: no} general=no`, failed: refused(errGuardAway, onSocket(action("act"))),
			wantFailed: []string{"opens /next (n=7)" + note}},
		{cause: causeAction, name: "guard", over: onItsSocket, hearsFailed: `reply to "act" (n=7): {_general: no} general=no`, failed: refused(errGuardAway, besideSocket(action("act"))),
			wantFailed: []string{"opens /next", byHTTP + note}},
		{cause: causeLink, name: "link", over: "socket", worked: mounts(away, onSocket(action(actionNavigate))), failed: mounts(fails, onSocket(action(actionNavigate))),
			want: []string{"opens /next (n=7) done replace" + note}, wantFailed: []string{"opens /next (n=7) replace" + note}},
		{cause: causeUpload, name: "end of an upload", over: "socket", hears: `reply to "upload_away_complete" (n=7): photo=`, opts: ofFile, before: startSocketUpload("away"), worked: endSocketUpload,
			want: []string{"opens /next (n=7) done" + note}},
		{cause: causeUpload, name: "end of an upload that fails", over: "socket", hearsFailed: `reply to "upload_fail_complete" (n=7): {_general: no} photo= general=no`, opts: ofFile, before: startSocketUpload("fail"), failed: endSocketUpload,
			wantFailed: []string{"opens /next (n=7)" + note}},
		{cause: causePush, name: "push", over: "socket", hears: `push:`, worked: published("away"), failed: published("awayAndFail"),
			want: []string{"opens /next done" + note}},
		{cause: causeRemount, name: "Remount", over: "socket", worked: mounts(away, remount), failed: mounts(fails, remount),
			want: []string{"opens /next done replace" + note}},
		{cause: causeSync, name: "tab sync", over: "socket", worked: mounts(away, tabSync), failed: mounts(fails, tabSync),
			want: []string{"opens /next done replace" + note}},
		{cause: causeAsync, name: "result of an Async", over: "socket", hears: `push (n=5): loading=false`, hearsFailed: `push (n=5): loading=false general=no`, worked: load("async", away), failed: load("async", fails),
			want: []string{`reply to "load" (n=5): loading=true`, "opens /next (n=5) done" + note}, wantFailed: []string{`reply to "load" (n=5): loading=true`, "opens /next (n=5)" + note}},
		{cause: causeStream, name: "event of a stream", over: "socket", hears: `push (n=5):`, worked: load("stream", away), failed: load("stream", fails),
			want: []string{`reply to "load" (n=5):`, "opens /next (n=5) done" + note}, wantFailed: []string{`reply to "load" (n=5):`}},
		{cause: causeFull, name: "full page", over: "socket", worked: onSocket(action(actionFull)), want: []string{`reply to "__full__": full page`}},
	}
}

func onOther(message string) func(*causeBrowser) {
	return func(b *causeBrowser) { b.send("other", message) }
}

type replyCause struct {
	cause            turnCause
	name, over       string
	opts             []Option
	before           func(*causeBrowser)
	worked, failed   func(*causeBrowser)
	want, wantFailed []string // the messages, and the status with the headers over HTTP
	hears            string   // the message that has the events
	hearsFailed      string
}

// observe runs the cause with a method that works, or with one that fails.
func (c replyCause) observe(t *testing.T, fails, pushes bool) (got effects, ran bool) {
	do := c.worked
	if fails {
		do = c.failed
	}
	if do == nil {
		return got, false
	}
	synctest.Test(t, func(t *testing.T) {
		got = cause{over: c.over, opts: c.opts, before: c.before, do: func(b *causeBrowser) {
			b.app.pushes = pushes
			do(b)
		}}.observe(t)
	})
	return got, true
}

func (c replyCause) test(t *testing.T, run func(t *testing.T, fails bool)) {
	for _, fails := range []bool{false, true} {
		t.Run(strings.ReplaceAll(fmt.Sprint(c.name, " ", c.over, " fails=", fails), " ", "_"), func(t *testing.T) { run(t, fails) })
	}
}

// TestEachCauseRedirect runs each cause with a method that redirects, and one time with a method
// that redirects and then fails.
func TestEachCauseRedirect(t *testing.T) {
	t.Chdir(t.TempDir()) // for .uploads
	seen := map[turnCause]bool{}
	for _, c := range eachReply() {
		seen[c.cause] = true
		c.test(t, func(t *testing.T, fails bool) {
			got, ran := c.observe(t, fails, false)
			have, want := got.this, c.want
			if fails {
				want = c.wantFailed
			}
			if got.answer != "" {
				have = append(have, got.answer)
			}
			if ran && strings.Join(have, "\n") != strings.Join(want, "\n") {
				t.Errorf("got\n\t%s\nwant\n\t%s", strings.Join(have, "\n\t"), strings.Join(want, "\n\t"))
			}
		})
	}
	for c := range causes {
		if !seen[turnCause(c)] {
			t.Errorf("the cause %q has no line", causes[c].name)
		}
	}
}

// TestEachCauseEvents runs each cause with a method that calls Push two times. The events go out
// one time, in the message of this method and to no other tab. If no message can bring them, the
// log says it.
func TestEachCauseEvents(t *testing.T) {
	t.Chdir(t.TempDir()) // for .uploads
	const events = " row.pulse=map[n:1] row.stop=<nil>"
	for _, c := range eachReply() {
		c.test(t, func(t *testing.T, fails bool) {
			got, ran := c.observe(t, fails, true)
			if !ran || c.cause == causeFull {
				return
			}
			want := c.hears
			if fails {
				want = c.hearsFailed
			}
			var have []string
			for _, line := range got.this {
				if before, ok := strings.CutSuffix(line, events); ok {
					have = append(have, before)
				} else if strings.Contains(line, "pulse") {
					t.Errorf("the events come in the wrong form: %s", line)
				}
			}
			if strings.Join(have, "\n") != want {
				t.Errorf("the events came with %q, want %q", have, want)
			}
			if strings.Contains(strings.Join(got.other, ""), "pulse") {
				t.Errorf("a different tab got the events: %q", got.other)
			}
			warned := strings.Contains(strings.Join(got.log, "\n"), "ctx.Push calls in")
			if inMount := c.cause == 0 && c.name != "guard" && c.name != "action" || causes[c.cause].mounts; warned != inMount {
				t.Errorf("the log has %q", got.log)
			}
		})
	}
}
