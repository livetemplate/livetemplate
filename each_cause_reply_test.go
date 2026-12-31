package livetemplate

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// away asks for all that a reply can have beside the update.
func (a *causeApp) away(s causeState, ctx *Context, how string) (causeState, error) {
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

		{cause: causeAction, name: "action", over: "socket", worked: onSocket(action("away")), failed: onSocket(action("awayAndFail")),
			want: []string{"opens /next (n=7) done" + note}, wantFailed: []string{"opens /next (n=7)" + note}},
		{cause: causeAction, name: "action", over: onItsSocket, worked: besideSocket(action("away")), failed: besideSocket(action("awayAndFail")),
			want: []string{"opens /next done", "200 " + cookie + "X-Lvt-Done=1 X-Lvt-Location=/next" + note}, wantFailed: []string{"opens /next", byHTTP + note}},
		{cause: causeAction, name: "action", over: "form", worked: asForm("away"), failed: asForm("awayAndFail"),
			want: []string{"", "303 Location=/next" + note}, wantFailed: []string{"", "303 Location=/next" + note}},
		{cause: causeAction, name: "guard", over: "socket", failed: refused(errGuardAway, onSocket(action("act"))),
			wantFailed: []string{"opens /next (n=7)" + note}},
		{cause: causeAction, name: "guard", over: onItsSocket, failed: refused(errGuardAway, besideSocket(action("act"))),
			wantFailed: []string{"opens /next", byHTTP + note}},
		{cause: causeLink, name: "link", over: "socket", worked: mounts(away, onSocket(action(actionNavigate))), failed: mounts(fails, onSocket(action(actionNavigate))),
			want: []string{"opens /next (n=7) done replace" + note}, wantFailed: []string{"opens /next (n=7) replace" + note}},
		{cause: causeUpload, name: "end of an upload", over: "socket", opts: ofFile, before: startSocketUpload("away"), worked: endSocketUpload,
			want: []string{"opens /next (n=7) done" + note}},
		{cause: causeUpload, name: "end of an upload that fails", over: "socket", opts: ofFile, before: startSocketUpload("fail"), failed: endSocketUpload,
			wantFailed: []string{"opens /next (n=7)" + note}},
		{cause: causePush, name: "push", over: "socket", worked: published("away"), failed: published("awayAndFail"),
			want: []string{"opens /next done" + note}},
		{cause: causeRemount, name: "Remount", over: "socket", worked: mounts(away, remount), failed: mounts(fails, remount),
			want: []string{"opens /next done replace" + note}},
		{cause: causeSync, name: "tab sync", over: "socket", worked: mounts(away, tabSync), failed: mounts(fails, tabSync),
			want: []string{"opens /next done replace" + note}},
		{cause: causeAsync, name: "result of an Async", over: "socket", worked: load("async", away), failed: load("async", fails),
			want: []string{`reply to "load" (n=5): loading=true`, "opens /next (n=5) done" + note}, wantFailed: []string{`reply to "load" (n=5): loading=true`, "opens /next (n=5)" + note}},
		{cause: causeStream, name: "event of a stream", over: "socket", worked: load("stream", away), failed: load("stream", fails),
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
}

// TestEachCauseRedirect runs each cause with a method that redirects, and one time with a method
// that redirects and then fails.
func TestEachCauseRedirect(t *testing.T) {
	t.Chdir(t.TempDir()) // for .uploads
	seen := map[turnCause]bool{}
	for _, c := range eachReply() {
		seen[c.cause] = true
		for name, line := range map[string]struct {
			do   func(*causeBrowser)
			want []string
		}{"works": {c.worked, c.want}, "fails": {c.failed, c.wantFailed}} {
			if line.do == nil {
				continue
			}
			t.Run(strings.ReplaceAll(c.name+" "+c.over+" "+name, " ", "_"), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					do := line.do
					got := cause{over: c.over, opts: c.opts, before: c.before, do: do}.observe(t)
					have := got.this
					if got.answer != "" {
						have = append(have, got.answer)
					}
					if strings.Join(have, "\n") != strings.Join(line.want, "\n") {
						t.Errorf("got\n\t%s\nwant\n\t%s", strings.Join(have, "\n\t"), strings.Join(line.want, "\n\t"))
					}
				})
			})
		}
	}
	for c := range causes {
		if !seen[turnCause(c)] {
			t.Errorf("the cause %q has no line", causes[c].name)
		}
	}
}
