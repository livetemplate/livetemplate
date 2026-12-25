package livetemplate

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

type jsonAnswerController struct{}

func (jsonAnswerController) Mount(s directState, ctx *Context) (directState, error) {
	switch ctx.GetString("mount") {
	case "missing":
		return s, ErrNotFound
	case "fails":
		return s, errors.New("the database is away")
	case "leaves":
		return s, ctx.Redirect("/other", http.StatusSeeOther)
	}
	return s, nil
}

func (jsonAnswerController) Save(s directState, _ *Context) (directState, error) { return s, nil }

// signedOut refuses each request with the query "signedout".
type signedOut struct{ AnonymousAuthenticator }

func (*signedOut) Identify(r *http.Request) (string, error) {
	if r.URL.Query().Has("signedout") {
		return "", errors.New("no session")
	}
	return "", nil
}

// The JSON answers have the address of the page. When the browser keeps one, Back
// shows it in place of the page. The Cache-Control of an app is for its page.
func TestBackGetsNoJSONFromTheCache(t *testing.T) {
	const ofApp = "public, max-age=60"
	tmpl := Must(New("cache", WithAuthenticator(&signedOut{}), WithWebSocketDisabled(), WithParseText(`<p>{{.Ref}}</p>`),
		WithUpload("avatar", UploadConfig{Mode: UploadModeDirect, External: &mockPresigner{meta: UploadMeta{Uploader: "s3", URL: "https://cdn.example/a"}}})))
	live := tmpl.Handle(jsonAnswerController{}, AsState(&directState{}))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", ofApp)
		w.Header().Set("Vary", "Cookie")
		live.ServeHTTP(w, r)
	}))
	defer srv.Close()
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	const start = `{"action":"upload_start","upload_name":"avatar","files":[{"name":"a.png","type":"image/png","size":5}]}`
	for _, c := range []struct {
		name, method, query, accept, phase, body string
		status                                   int
		cache                                    string
	}{
		{"the page", "GET", "", "text/html", "", "", 200, ofApp},
		{"the first tree", "GET", "", "application/json", "", "", 200, "no-store"},
		{"no such page", "GET", "?mount=missing", "application/json", "", "", 404, "no-store"},
		{"no such page, for a person", "GET", "?mount=missing", "text/html", "", "", 404, ofApp},
		{"a page with an error", "GET", "?mount=fails", "application/json", "", "", 500, "no-store"},
		{"a page that redirects", "GET", "?mount=leaves", "application/json", "", "", 303, "no-store"},
		{"signed out", "GET", "?signedout", "application/json", "", "", 401, "no-store"},
		{"an action", "POST", "", "application/json", "", `{"action":"save"}`, 200, "no-store"},
		{"no JSON", "POST", "", "application/json", "", `{`, 400, "no-store"},
		{"start of an upload", "POST", "", "application/json", "start", start, 200, "no-store"},
		{"start of an upload without Accept", "POST", "", "", "start", start, 200, "no-store"},
		{"HEAD", "HEAD", "", "text/html", "", "", 200, ofApp},
	} {
		t.Run(c.name, func(t *testing.T) {
			req, _ := http.NewRequest(c.method, srv.URL+"/"+c.query, strings.NewReader(c.body))
			req.Header.Set("Accept", c.accept)
			req.Header.Set("Content-Type", "application/json")
			if c.phase != "" {
				req.Header.Set("X-Lvt-Upload", c.phase)
			}
			resp, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode != c.status {
				t.Fatalf("status %d, want %d: %s", resp.StatusCode, c.status, body)
			}
			if got := resp.Header.Values("Cache-Control"); !slices.Equal(got, []string{c.cache}) {
				t.Errorf("Cache-Control %q, want %q", got, c.cache)
			}
			if got := resp.Header.Values("Vary"); !slices.Contains(got, "Accept") || !slices.Contains(got, "Cookie") {
				t.Errorf("Vary %q, want Accept and the Cookie of the app", got)
			}
		})
	}
}
