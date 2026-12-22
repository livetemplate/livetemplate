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

func do(t *testing.T, method, url, body string, header ...string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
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
	resp, body := do(t, "GET", url, "", "Accept", "application/json")
	var v T
	if err := json.Unmarshal([]byte(body), &v); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: %s, %v\n%s", url, resp.Status, err, body)
	}
	return v
}

// postAll is a post that writes the part of each line.
func postAll(t *testing.T) string {
	t.Helper()
	body := map[string]any{"Version": Version}
	for _, l := range Lines() {
		m, seg := body, strings.Split(l.Path, ".")
		for _, s := range seg[:len(seg)-1] {
			if m[s] == nil {
				m[s] = map[string]any{}
			}
			m = m[s].(map[string]any)
		}
		m[seg[len(seg)-1]] = map[string]any{"None": true}
	}
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func ptr[T any](v T) *T { return &v }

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
			if resp, _ := do(t, "GET", url+id, ""); resp.StatusCode != http.StatusNotFound {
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
						if resp, body := do(t, "GET", url, ""); resp.StatusCode != http.StatusOK {
							t.Errorf("%s: %s %s", url, resp.Status, body)
						}
					}
					if resp, body := do(t, "POST", one+"/browser", postAll(t), "Origin", srv.URL); resp.StatusCode != http.StatusNoContent {
						t.Errorf("post: %s %s", resp.Status, body)
					}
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
			r := httptest.NewRequest("POST", fmt.Sprintf("/updates/%d/browser", id), strings.NewReader(postAll(t)))
			r.Host = host
			r.Header.Set("Origin", "http://"+host)
			w := httptest.NewRecorder()
			rec.ServeHTTP(w, r)
			if (w.Code == http.StatusForbidden) != (want == 403) {
				t.Errorf("host %q, post: %d", host, w.Code)
			}
		}
	})

	t.Run("policy", func(t *testing.T) {
		rec, srv := newServer(t)
		id := rec.Add(Record{})
		for _, path := range []string{"", "contract", "updates", "updates/" + strconv.FormatUint(id, 10), "saved/none"} {
			resp, _ := do(t, "GET", srv.URL+"/inspect/"+path, "")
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

	t.Run("page", func(t *testing.T) {
		_, srv := newServer(t)
		resp, body := do(t, "GET", srv.URL+"/inspect/", "")
		if resp.StatusCode != http.StatusOK || !strings.HasPrefix(body, "<!DOCTYPE html>") {
			t.Errorf("GET /inspect/: %s", resp.Status)
		}
		if resp, _ := do(t, "GET", srv.URL+"/inspect/contract", ""); resp.Header.Get("Content-Type") != "application/json" {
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
		rec.Save("bug", Saved{Catalogue: Catalogue{Template: "<p>"}, Records: []Record{{ID: 4, Title: "four"}}})
		s := getJSON[Saved](t, srv.URL+"/inspect/saved/bug")
		if len(s.Records) != 1 || s.Records[0].ID != 4 || s.Records[0].Title != "four" || s.Catalogue.Template != "<p>" {
			t.Errorf("saved set %+v", s)
		}
		resp, body := do(t, "GET", srv.URL+"/inspect/saved/bug", "", "Accept", "text/html,*/*")
		if !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") || !strings.HasPrefix(body, "<!DOCTYPE html>") || resp.Header.Get("Vary") != "Accept" {
			t.Errorf("a browser gets %v", resp.Header)
		}
		if resp, _ := do(t, "GET", srv.URL+"/inspect/saved/other", "", "Accept", "text/html"); resp.StatusCode != http.StatusNotFound {
			t.Errorf("an unknown set gives %s, want 404", resp.Status)
		}
	})

	t.Run("browser_post", func(t *testing.T) {
		rec, srv := newServer(t)
		id := rec.Add(Record{Title: "t", Correct: Part[string]{Source: SourceExample, Value: ptr("<p>")}, Stages: map[string]Stage{
			"encode": {Data: Part[json.RawMessage]{Source: SourceCore, Value: ptr(json.RawMessage(`1`))}},
			"diff":   {Rules: map[string]Part[[]Decision]{"c": {Source: SourceCore, Value: &[]Decision{}}}},
		}})
		one := srv.URL + "/inspect/updates/" + strconv.FormatUint(id, 10)
		url := one + "/browser"
		const good = `{"Version":2,"After":{"Value":"<p>"},"Before":{"Source":"core","None":true},"Stages":{"merge":{"Data":{"Value":{"After":1}},"Rules":{"u":{"Value":[{"Rule":"u1","Applied":true}]}},"Check":{"Value":{"OK":true}}}}}`
		for _, c := range []struct {
			name, url, origin, body string
			want                    int
		}{
			{"no origin", url, "", good, http.StatusForbidden},
			{"another origin", url, "http://example.com", good, http.StatusForbidden},
			{"another scheme", url, strings.Replace(srv.URL, "http:", "https:", 1), good, http.StatusForbidden},
			{"too large", url, srv.URL, `{"Version":2,"After":{"Value":"` + strings.Repeat("a", 1<<20) + `"}}`, http.StatusRequestEntityTooLarge},
			{"too large after the record", url, srv.URL, good + strings.Repeat(" ", 1<<20), http.StatusRequestEntityTooLarge},
			{"two records", url, srv.URL, good + good, http.StatusBadRequest},
			{"no version", url, srv.URL, `{"After":{"Value":"x"}}`, http.StatusBadRequest},
			{"another version", url, srv.URL, `{"Version":1,"After":{"Value":"x"}}`, http.StatusBadRequest},
			{"not json", url, srv.URL, `{`, http.StatusBadRequest},
			{"unknown id", srv.URL + "/inspect/updates/0/browser", srv.URL, good, http.StatusNotFound},
			{"a part of core", url, srv.URL, `{"Version":2,"After":{"Value":"x"},"Stages":{"encode":{"Data":{"Value":2}},"merge":{"Data":{"Value":2}},"diff":{"Rules":{"l":{"Value":[]}}}}}`, http.StatusConflict},
			{"a part of the example", url, srv.URL, `{"Version":2,"Correct":{"Value":"x"}}`, http.StatusConflict},
			{"unknown stage", url, srv.URL, `{"Version":2,"Stages":{"nope":{"Data":{"Value":2}}}}`, http.StatusBadRequest},
			{"unknown list", url, srv.URL, `{"Version":2,"Stages":{"merge":{"Rules":{"zz":{"Value":[]}}}}}`, http.StatusBadRequest},
			{"a stage with no check", url, srv.URL, `{"Version":2,"Stages":{"decode":{"Check":{"Value":{}}}}}`, http.StatusBadRequest},
		} {
			if resp, body := do(t, "POST", c.url, c.body, "Origin", c.origin); resp.StatusCode != c.want {
				t.Errorf("%s: %s, want %d: %s", c.name, resp.Status, c.want, body)
			}
		}
		if r := getJSON[Record](t, one); r.After.Source != "" || len(r.Stages) != 2 || len(r.Stages["diff"].Rules) != 1 {
			t.Fatalf("a refused post changed the record: %+v", r)
		}
		for range 2 { // the browser can write its own part again
			if resp, body := do(t, "POST", url, good, "Origin", srv.URL); resp.StatusCode != http.StatusNoContent {
				t.Fatalf("a good post: %s: %s", resp.Status, body)
			}
		}
		r := getJSON[Record](t, one)
		m := r.Stages["merge"]
		if r.After.Source != SourceClient || *r.After.Value != "<p>" || r.Before.Source != SourceClient || !r.Before.None ||
			m.Data.Source != SourceClient || string(*m.Data.Value) != `{"After":1}` || m.Rules["u"].Source != SourceClient || m.Check.Source != SourceClient {
			t.Errorf("a part has the wrong source or value: %+v", r)
		}
		if e := r.Stages["encode"].Data; e.Source != SourceCore || string(*e.Value) != "1" || *r.Correct.Value != "<p>" || r.Verdict.Source != "" {
			t.Errorf("a part that the browser did not write changed: %+v", r)
		}
	})
	t.Run("browser_post writes each line", func(t *testing.T) {
		rec, srv := newServer(t)
		one := srv.URL + "/inspect/updates/" + strconv.FormatUint(rec.Add(Record{}), 10)
		if resp, body := do(t, "POST", one+"/browser", postAll(t), "Origin", srv.URL); resp.StatusCode != http.StatusNoContent {
			t.Fatalf("%s %s", resp.Status, body)
		}
		_, got := do(t, "GET", one, "")
		if n := strings.Count(got, `{"Source":"client","None":true,"Value":null}`); n != 52 {
			t.Errorf("%d parts came back from the browser, want 52", n)
		}
	})

	t.Run("browser_post over https", func(t *testing.T) {
		rec, _ := newServer(t)
		srv := httptest.NewTLSServer(rec)
		defer srv.Close()
		req, err := http.NewRequest("POST", fmt.Sprintf("%s/updates/%d/browser", srv.URL, rec.Add(Record{})), strings.NewReader(postAll(t)))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", srv.URL)
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusNoContent {
			t.Errorf("%s", resp.Status)
		}
	})
}
