package inspect

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func newServer(t *testing.T) (*Recorder, *httptest.Server) {
	t.Helper()
	rec := NewRecorder(Info{CoreCommit: "c0re", ClientCommit: "cl1ent"}, func() string { return "behind: abc" })
	mux := http.NewServeMux()
	mux.Handle("/inspect/", http.StripPrefix("/inspect", rec))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return rec, srv
}

func get(t *testing.T, url string, header ...string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, string(b)
}

func getJSON[T any](t *testing.T, url string) T {
	t.Helper()
	resp, body := get(t, url, "Accept", "application/json")
	var v T
	if err := json.Unmarshal([]byte(body), &v); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: %s, %v\n%s", url, resp.Status, err, body)
	}
	return v
}

func TestReleaseOf(t *testing.T) {
	const core = "github.com/livetemplate/livetemplate"
	for _, c := range []struct {
		dep  debug.Module
		want string
	}{
		{debug.Module{Path: core, Version: "v0.40.1"}, "v0.40.1"},
		{debug.Module{Path: core, Version: "v0.40.2-0.20261222120000-0123456789ab"}, ""},
		{debug.Module{Path: core, Version: "v0.40.1", Replace: &debug.Module{Path: "../livetemplate"}}, ""},
	} {
		if got := releaseOf(&debug.BuildInfo{Deps: []*debug.Module{{Path: "other", Version: "v1.0.0"}, &c.dep}}); got != c.want {
			t.Errorf("%+v gives %q, want %q", c.dep, got, c.want)
		}
	}
}

func TestHandler(t *testing.T) {
	t.Run("updates", func(t *testing.T) {
		rec, srv := newServer(t)
		if got := getJSON[Updates](t, srv.URL+"/inspect/updates"); got.List == nil || len(got.List) != 0 || got.Status != "behind: abc" {
			t.Errorf("a new recorder has the updates %+v, want an empty list and the status", got)
		}
		const kept = 100
		var ids []uint64
		for i := range kept + 5 {
			ids = append(ids, rec.Add(Record{Title: "update " + strconv.Itoa(i)}))
		}
		list := getJSON[Updates](t, srv.URL+"/inspect/updates").List
		if len(list) != kept || list[0].ID != ids[5] || list[0].Title != "update 5" || list[kept-1].ID != ids[kept+4] {
			t.Errorf("%d updates, from %+v", len(list), list[0])
		}
		url := srv.URL + "/inspect/updates/"
		if r := getJSON[Record](t, url+strconv.FormatUint(ids[7], 10)); r.ID != ids[7] || r.Title != "update 7" || r.Version != Version {
			t.Errorf("record %+v", r)
		}
		for _, id := range []string{strconv.FormatUint(ids[0], 10), "0", "x", "-1"} {
			if resp, _ := get(t, url+id); resp.StatusCode != http.StatusNotFound {
				t.Errorf("GET %s: %s, want 404", id, resp.Status)
			}
		}
	})

	t.Run("two recorders share no id and no start", func(t *testing.T) {
		a, sa := newServer(t)
		b, sb := newServer(t)
		if x, y := a.Add(Record{}), b.Add(Record{}); x == y {
			t.Errorf("both recorders gave id %d", x)
		}
		if x, y := getJSON[Updates](t, sa.URL+"/inspect/updates"), getJSON[Updates](t, sb.URL+"/inspect/updates"); x.Start == "" || x.Start == y.Start {
			t.Errorf("the recorders have the starts %q and %q", x.Start, y.Start)
		}
	})

	t.Run("a slow reader does not block Add", func(t *testing.T) {
		rec, srv := newServer(t)
		page := strings.Repeat("a", 32<<20)
		id := rec.Add(Record{After: Part[string]{Source: SourceCore, Value: &page}})
		conn, err := net.Dial("tcp", srv.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.Close() }()
		if _, err := fmt.Fprintf(conn, "GET /inspect/updates/%d HTTP/1.1\r\nHost: x\r\n\r\n", id); err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Read(make([]byte, 1)); err != nil { // the server writes, and nobody reads the rest
			t.Fatal(err)
		}
		done := make(chan struct{})
		go func() { rec.Add(Record{}); close(done) }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("Add waits for a client that does not read")
		}
	})

	t.Run("calls at the same time", func(t *testing.T) {
		rec, srv := newServer(t)
		id := rec.Add(Record{})
		one := srv.URL + "/inspect/updates/" + strconv.FormatUint(id, 10)
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() {
				for range 10 {
					rec.Add(Record{})
					rec.Save("s", Saved{})
					for _, url := range []string{one, srv.URL + "/inspect/updates", srv.URL + "/inspect/contract", srv.URL + "/inspect/saved/s"} {
						if resp, body := get(t, url); resp.StatusCode != http.StatusOK {
							t.Errorf("%s: %s %s", url, resp.Status, body)
						}
					}
					id := rec.NextID()
					rec.Start(Record{ID: id}, "a")
					rec.Answer("a", []byte(answerTo(id)))
					rec.Sent(id)
				}
			})
		}
		wg.Wait()
		list := getJSON[Updates](t, srv.URL+"/inspect/updates").List
		if !slices.IsSortedFunc(list, func(a, b Summary) int { return cmp.Compare(a.ID, b.ID) }) {
			t.Errorf("the updates are not in the order of their ids: %v", list)
		}
	})

	t.Run("host", func(t *testing.T) {
		rec := NewRecorder(Info{Hosts: []string{"dev.internal", ""}}, nil)
		id := rec.Add(Record{})
		for host, want := range map[string]int{
			"127.0.0.1:80": 200, "[::1]:80": 200, "[::1]": 200, "10.1.2.3": 200, "localhost:8091": 200, "LOCALHOST": 200, "localhost.:80": 200, "app.localhost": 200, "dev.internal.": 200, "notlocalhost": 403, "dev.internal:8091": 200, "Dev.Internal": 200,
			"evil.example:80": 403, "evil.example": 403, "127.0.0.1.evil.example": 403, "localhost.evil.example": 403, "x.dev.internal": 403, "": 403,
		} {
			for _, path := range []string{"/", "/updates", "/contract", fmt.Sprintf("/updates/%d", id)} {
				r := httptest.NewRequest("GET", path, nil)
				r.Host = host
				w := httptest.NewRecorder()
				rec.ServeHTTP(w, r)
				if w.Code != want {
					t.Errorf("host %q, %s: %d, want %d", host, path, w.Code, want)
				}
			}
		}
	})

	t.Run("policy", func(t *testing.T) {
		rec, srv := newServer(t)
		id := rec.Add(Record{})
		for _, path := range []string{"", "contract", "updates", "updates/" + strconv.FormatUint(id, 10), "saved/none"} {
			resp, _ := get(t, srv.URL+"/inspect/"+path)
			csp := resp.Header.Get("Content-Security-Policy")
			for _, want := range []string{"default-src 'none'", "script-src 'sha256-", "frame-src 'none'", "frame-ancestors 'none'", "form-action 'none'", "base-uri 'none'"} {
				if !strings.Contains(csp, want) {
					t.Errorf("GET /%s has the policy %q, want %s", path, csp, want)
				}
			}
			if got := resp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
				t.Errorf("GET /%s has X-Content-Type-Options %q", path, got)
			}
		}
		if !strings.Contains(string(page), `const SANDBOX="allow-same-origin";`) || strings.Count(string(page), "sandbox:") != 1 || strings.Count(string(page), `h("iframe"`) != 1 {
			t.Error("the page of the app must be in one frame, with the sandbox allow-same-origin and nothing else")
		}
	})

	t.Run("templates", func(t *testing.T) {
		rec, srv := newServer(t)
		rec.SetTemplate(Template{Name: "a/b c", Files: []File{{"page.tmpl", "old"}}})
		rec.SetTemplate(Template{Name: "a/b c", Files: []File{{"page.tmpl", "<p>"}}})
		if got := getJSON[Template](t, srv.URL+"/inspect/templates/a%2Fb%20c"); len(got.Files) != 1 || got.Files[0].Text != "<p>" {
			t.Errorf("the template is %+v", got)
		}
		for _, name := range []string{"page.tmpl", "handler.go", "..%2Fhandler.go", ""} { // it reads no file
			if resp, _ := get(t, srv.URL+"/inspect/templates/"+name); resp.StatusCode != http.StatusNotFound {
				t.Errorf("GET templates/%s: %s, want 404", name, resp.Status)
			}
		}
		log := NewLog(io.Discard, false)
		if log.SetTemplate(Template{Name: "a"}); len(log.template) != 0 {
			t.Error("a recorder that only writes a log keeps a template")
		}
	})

	t.Run("page", func(t *testing.T) {
		_, srv := newServer(t)
		resp, body := get(t, srv.URL+"/inspect/")
		if resp.StatusCode != http.StatusOK || !strings.HasPrefix(body, "<!DOCTYPE html>") {
			t.Errorf("GET /inspect/: %s", resp.Status)
		}
		if resp, _ := get(t, srv.URL+"/inspect/contract"); resp.Header.Get("Content-Type") != "application/json" {
			t.Errorf("the contract has the type %q", resp.Header.Get("Content-Type"))
		}
	})

	t.Run("contract", func(t *testing.T) {
		rec, srv := newServer(t)
		rec.Save("b", Saved{})
		rec.Save("a", Saved{})
		c := getJSON[Contract](t, srv.URL+"/inspect/contract")
		if c.Version != Version || len(c.Lines) != 52 || c.CoreCommit != "c0re" || c.ClientCommit != "cl1ent" || strings.Join(c.Saved, " ") != "a b" {
			t.Errorf("contract %+v", c)
		}
	})

	t.Run("saved", func(t *testing.T) {
		rec, srv := newServer(t)
		rec.Save("bug", Saved{Templates: []Template{{Name: "page"}}, Records: []Record{{ID: 4, Title: "four"}}})
		s := getJSON[Saved](t, srv.URL+"/inspect/saved/bug")
		if len(s.Records) != 1 || s.Records[0].ID != 4 || s.Records[0].Title != "four" || s.Templates[0].Name != "page" {
			t.Errorf("saved set %+v", s)
		}
		resp, body := get(t, srv.URL+"/inspect/saved/bug", "Accept", "text/html,*/*")
		if !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") || !strings.HasPrefix(body, "<!DOCTYPE html>") || resp.Header.Get("Vary") != "Accept" {
			t.Errorf("a browser gets %v", resp.Header)
		}
		if resp, _ := get(t, srv.URL+"/inspect/saved/other", "Accept", "text/html"); resp.StatusCode != http.StatusNotFound {
			t.Errorf("an unknown set gives %s, want 404", resp.Status)
		}
	})
}
