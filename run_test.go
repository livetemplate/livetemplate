package livetemplate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"slices"
	"testing"
	"testing/synctest"

	"github.com/livetemplate/livetemplate/internal/session"
)

// sendUpdate sends an update that is no reply.
func (h *liveHandler) sendUpdate(conn *session.Connection, state any) error {
	return h.sendPage(conn, conn.Send, state, nil)
}

// contextApp writes down what the Context of each method has.
type contextApp struct{ *causeApp }

// ofRequest is the key of a value in the context of each request.
type ofRequest struct{}

type withValue struct{ LiveHandler }

func (h withValue) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.LiveHandler.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ofRequest{}, true)))
}

func (a contextApp) note(method string, ctx *Context) {
	line := fmt.Sprintf("%s action=%q kind=%s", method, ctx.Action(), ctx.connectKind)
	if ctx.Subscribe("secret/"+method) == nil { // the ACL says no without a request
		line += " topics"
	}
	for _, has := range []struct {
		name string
		it   bool
	}{
		{"uploads", ctx.uploads != nil}, {"schema", ctx.formSchema != nil}, {"HTTP", ctx.IsHTTP()},
		{"inRequest", ctx.shared.inRequest}, {"trust", ctx.trustForwardedHeaders}, {"values", ctx.Value(ofRequest{}) != nil},
		{"own", ctx.session.(*localSession).caller != 0}, {"dispatched", ctx.session.(*localSession).fromDispatched},
	} {
		if has.it {
			line += " " + has.name
		}
	}
	if ctx.Submitter() != "" {
		line += " submitter=" + ctx.Submitter()
	}
	if ctx.Has("q") {
		line += " q=" + ctx.GetString("q")
	}
	if pageName(ctx) == "this" {
		a.add(&a.ran, line)
	}
}

func (a contextApp) Mount(s causeState, ctx *Context) (causeState, error) {
	a.note("Mount", ctx)
	a.mu.Lock()
	a.session = ctx.Session()
	a.mu.Unlock()
	return s, ctx.Subscribe("page/" + pageName(ctx))
}

func (a contextApp) Act(s causeState, ctx *Context) (causeState, error) {
	a.note("Act", ctx)
	return s, nil
}

func (a contextApp) UploadPhotoComplete(s causeState, ctx *Context) (causeState, error) {
	a.note("UploadPhotoComplete", ctx)
	return s, nil
}

func TestContextOfEachCause(t *testing.T) {
	t.Chdir(t.TempDir()) // for .uploads
	withQuery := func(name string) string {
		return fmt.Sprintf(`{"action":%q,"n":7,"submitter":"save","data":{"q":"new"}}`, name)
	}
	const (
		upgrade = "Mount action=\"\" kind=reconnect topics"
		post    = "Mount action=\"\" kind=action topics inRequest values"
	)
	for _, c := range []struct {
		name   string
		socket bool
		before func(*causeBrowser)
		do     func(*causeBrowser)
		want   []string
	}{
		{"action", true, nil, onSocket(withQuery("act")), []string{`Act action="act" kind=action topics uploads schema values own submitter=save q=new`}},
		{"link", true, nil, onSocket(withQuery(actionNavigate)), []string{upgrade + " uploads schema values own submitter=save q=new"}},
		{"remount after a link", true, onSocket(withQuery(actionNavigate)), remount, []string{upgrade + " schema dispatched q=new"}},
		{"remount", true, nil, remount, []string{upgrade + " schema dispatched"}},
		{"tab sync", true, nil, func(b *causeBrowser) { b.send("other", action("sync")) }, []string{upgrade + " schema dispatched"}},
		{"push", true, nil, func(b *causeBrowser) {
			if err := b.app.session.TriggerAction("act", map[string]any{"q": "new"}); err != nil {
				b.Error(err)
			}
		}, []string{`Act action="act" kind=action schema dispatched q=new`}},
		{"end of an upload", true, startSocketUpload("photo"), endSocketUpload, []string{`UploadPhotoComplete action="upload_photo_complete" kind=action uploads values own`}},
		{"action over HTTP", false, nil, overHTTP(withQuery("act")), []string{post, `Act action="act" kind=action topics uploads schema HTTP inRequest trust values submitter=save q=new`}},
		{"end of an upload over HTTP", false, startHTTPUpload("photo"), endHTTPUpload, []string{post, `UploadPhotoComplete action="upload_photo_complete" kind=action topics uploads schema HTTP inRequest trust values`}},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				app := &causeApp{stored: map[string]any{}}
				b := &causeBrowser{T: t, app: app, sockets: causeSockets{}}
				b.handler = withValue{Must(New("cause", WithParseText(causePage), WithUpgrader(b.sockets), WithAuthenticator(app), WithSessionStore(app),
					WithTopicACL(func(_, _ string, r *http.Request) (bool, error) { return r != nil, nil }), WithMessageRateLimit(0, 0),
					WithUpload("photo", UploadConfig{Mode: UploadModeDirect, External: uniqueAddress{}}),
				)).Handle(contextApp{app}, AsState(&causeState{}))}
				b.open("other")
				if c.socket {
					b.open("this")
				}
				if c.before != nil {
					c.before(b)
					synctest.Wait()
				}
				app.forget()
				c.do(b)
				synctest.Wait()
				app.mu.Lock()
				got := slices.Clone(app.ran)
				app.mu.Unlock()
				if !slices.Equal(got, c.want) {
					t.Errorf("\n got %q\nwant %q", got, c.want)
				}
				for _, s := range b.sockets {
					_ = s.Close()
				}
				if err := b.handler.Shutdown(context.Background()); err != nil {
					t.Error(err)
				}
			})
		})
	}
}

type fileErrorApp struct{}

func (fileErrorApp) Submit(s causeState, _ *Context) (causeState, error) {
	return s, MultiError{{Field: "scan", Message: "from the action"}}
}

// If the server refuses a file, and the action has an error at the same field, the page
// shows the error of the action.
func TestActionErrorAtTheFieldOfARefusedFile(t *testing.T) {
	h := Must(New("cause", append(onlyPDF, WithParseText(causePage))...)).Handle(fileErrorApp{}, AsState(&causeState{}))
	b := &causeBrowser{T: t, app: &causeApp{stored: map[string]any{}}, handler: h}
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	file, err := form.CreateFormFile("scan", "cat.png")
	if err == nil {
		_, err = file.Write([]byte("hello"))
	}
	if err = errors.Join(err, form.Close()); err != nil {
		t.Fatal(err)
	}
	w := b.request(http.MethodPost, body.String(), "Content-Type", form.FormDataContentType(), "Accept", "application/json")
	if got := describe(w.Body.String()); got != `reply to "submit": {scan: from the action} full page` {
		t.Error(got)
	}
}
