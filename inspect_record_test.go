package livetemplate

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/gorilla/websocket"
	"github.com/livetemplate/livetemplate/inspect"
	"github.com/livetemplate/livetemplate/internal/fuzz/generators"
	"pgregory.net/rapid"
)

// data reads the data of a stage.
func data[T any](t testing.TB, r inspect.Record, stage string) (v T) {
	t.Helper()
	p := r.Stages[stage].Data
	if p.Value == nil {
		t.Fatalf("%s has no data at %s", r.Title, stage)
	}
	if err := json.Unmarshal(*p.Value, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func decisions(r inspect.Record, stage, list string) []inspect.Decision {
	if p := r.Stages[stage].Rules[list]; p.Value != nil {
		return *p.Value
	}
	return nil
}

// ruleAt gives the ids of the rules of a list that applied at a place.
func ruleAt(r inspect.Record, stage, list, at string) (ids []string) {
	for _, d := range decisions(r, stage, list) {
		if d.Applied && d.At == at {
			ids = append(ids, d.Rule)
		}
	}
	return ids
}

// TestInspectRandomUpdates holds the record against the message, for random
// templates. A branch of Diff that records nothing, or twice, fails here.
func TestInspectRandomUpdates(t *testing.T) {
	ops := map[string]string{"r": "l1", "u": "l2", "a": "l3", "p": "l3", "i": "l3", "o": "l4"}
	rapid.Check(t, func(rt *rapid.T) {
		c := generators.GenUpdateCase().Draw(rt, "case")
		rec := inspect.NewRecorder(inspect.Info{}, nil)
		tmpl, err := New("page", WithInspect(rec))
		if err != nil {
			rt.Fatal(err)
		}
		if _, err := tmpl.Parse(c.Template); err != nil {
			rt.Fatal(err)
		}
		for i, state := range c.States {
			var out bytes.Buffer
			if err := tmpl.ExecuteUpdates(&out, state); err != nil {
				rt.Fatal(err)
			}
			records := rec.Records()
			r := records[len(records)-1]
			fail := func(why string, args ...any) {
				rt.Helper()
				rt.Fatalf(why+"\nthe case:\n%s", append(args, foundJSON(c, i))...)
			}
			if len(records) != i+1 {
				fail("%d records after %d updates", len(records), i+1)
			}
			sum, names := 0, 2
			for _, s := range *r.Sizes.Value {
				sum += s.Bytes
				names += 8 * (1 + strings.Count(s.At, "."))
			}
			if sum != out.Len() {
				fail("the sizes add up to %d, and the message has %d bytes", sum, out.Len())
			}
			for _, s := range *r.Sizes.Value {
				if s.Label == "the rest" && s.Bytes > names {
					fail("the rest has %d bytes: %+v", s.Bytes, *r.Sizes.Value)
				}
			}
			if i == 0 {
				continue
			}
			var sent map[string]json.RawMessage
			if err := json.Unmarshal(out.Bytes(), &sent); err != nil {
				rt.Fatal(err)
			}
			var was map[string]json.RawMessage
			if err := json.Unmarshal(data[inspect.DiffData](t, r, "diff").Old, &was); err != nil {
				rt.Fatal(err)
			}
			for slot := range was {
				if slot[0] < '0' || slot[0] > '9' {
					continue
				}
				rules := ruleAt(r, "diff", "c", slot)
				value, isSent := sent[slot]
				if len(rules) != 1 || isSent && rules[0] == "c3" || !isSent && !slices.Contains([]string{"c3", "c4", "c6"}, rules[0]) {
					fail("slot %s is sent: %v, and the rules are %v", slot, isSent, rules)
				}
				var list [][]any
				if json.Unmarshal(value, &list) != nil {
					continue
				}
				want := map[string]bool{}
				for _, op := range list {
					want[ops[op[0].(string)]] = true
				}
				for _, d := range decisions(r, "diff", "l") {
					if d.At == slot && (d.Applied != want[d.Rule] || d.Stopped) {
						fail("the message has %s, and the record has %+v", value, d)
					}
				}
			}
		}
	})
}

// TestInspectKeepsRows: the next update takes the rows out of the server copy,
// so a record must not hold the copy itself.
func TestInspectKeepsRows(t *testing.T) {
	rec := inspect.NewRecorder(inspect.Info{}, nil)
	tmpl := Must(Must(New("page", WithInspect(rec))).Parse(`<ul>{{range .}}<li data-key="{{.}}">{{.}}</li>{{end}}</ul>`))
	for _, rows := range [][]string{{"a", "b"}, {"a", "b"}, {"a", "c"}} {
		if err := tmpl.ExecuteUpdates(io.Discard, rows); err != nil {
			t.Fatal(err)
		}
	}
	records := rec.Records()
	const ab = `{"0":{"d":[{"0":"a","1":"a"},{"0":"b","1":"b"}]`
	for i, r := range records {
		d, kept := data[inspect.DiffData](t, r, "diff"), data[inspect.RetainData](t, r, "retain")
		if i > 0 && !strings.HasPrefix(string(d.Old), ab) {
			t.Errorf("update %d has the old copy %s", i+1, d.Old)
		}
		if want := []string{"p2", "p3", "p4"}[i]; !slices.Equal(ruleAt(r, "retain", "p", "Page"), []string{want}) {
			t.Errorf("update %d has the rules %v, want %s", i+1, decisions(r, "retain", "p"), want)
		}
		if kept.Forms["0"] != "keys and a hash of each row" || !strings.Contains(string(kept.Tree), `"d":[`) {
			t.Errorf("update %d keeps %+v", i+1, kept)
		}
	}
	if u := *records[1].Unchanged.Value; u != 0 || len(*records[1].Sizes.Value) != 1 {
		t.Errorf("an update with no change has %d unchanged bytes and the sizes %+v", u, *records[1].Sizes.Value)
	}
}

// TestInspectErrors has the three ways in which an update can fail.
func TestInspectErrors(t *testing.T) {
	rec := inspect.NewRecorder(inspect.Info{}, nil)
	var complete []string
	rec.OnRecord(func(r inspect.Record) { complete = append(complete, r.Note) })
	run := func(src string, funcs map[string]any, states ...any) []inspect.Record {
		t.Helper()
		before := len(rec.Records())
		tmpl := Must(New("page", WithInspect(rec)))
		if _, err := tmpl.Funcs(funcs).Parse(src); err != nil {
			t.Fatal(err)
		}
		for _, s := range states {
			_ = tmpl.ExecuteUpdates(io.Discard, s)
		}
		return rec.Records()[before:]
	}
	noMessage := func(r inspect.Record, rule string) {
		t.Helper()
		if got := ruleAt(r, "retain", "p", "Page"); !slices.Equal(got, []string{rule}) {
			t.Errorf("the rules are %v, want %s", got, rule)
		}
		if !r.Stages["encode"].Data.None || !r.Stages["down"].Data.None || !r.Sizes.None || !r.Number.None || !r.Verdict.None || r.Note != "Core sent no message." {
			t.Errorf("a record without a message is %+v", r)
		}
	}

	bad := map[string]any{"check": func(ok bool) (string, error) {
		if !ok {
			return "", errors.New("not ok")
		}
		return "ok", nil
	}}
	rs := run(`<p>{{check .}}</p>`, bad, true, false, true)
	noMessage(rs[1], "p0")
	if why := decisions(rs[1], "retain", "p")[0].Because; !strings.Contains(why, "not ok") {
		t.Errorf("the reason of p0 is %q", why)
	}
	if got := ruleAt(rs[2], "diff", "c", "0"); !slices.Equal(got, []string{"c3"}) {
		t.Errorf("after an error, slot 0 has the rules %v", got)
	}

	const stops = `<ul>{{range .}}<li>{{.}}</li>{{if eq . "b"}}{{break}}{{end}}{{end}}</ul>`
	rs = run(stops, nil, []string{"a"}, []string{"a", "b"})
	noMessage(rs[1], "p5")

	// A function of OnRecord can use the template.
	own := inspect.NewRecorder(inspect.Info{}, nil)
	tmpl := Must(Must(New("page", WithInspect(own))).Parse(stops))
	own.OnRecord(func(inspect.Record) { _ = tmpl.Execute(io.Discard, []string{"a"}) })
	_ = tmpl.ExecuteUpdates(io.Discard, []string{"a"})
	ended := make(chan error, 1)
	go func() { ended <- tmpl.ExecuteUpdates(io.Discard, []string{"a", "b"}) }()
	select {
	case err := <-ended:
		if err == nil {
			t.Error("the update has no error")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the template is locked during OnRecord")
	}

	rs = run(stops, nil, []string{"b"}, []string{"b"}, []string{"a"})
	for i, want := range []string{"p1", "p1", "p2"} {
		if got := ruleAt(rs[i], "retain", "p", "Page"); !slices.Equal(got, []string{want}) {
			t.Errorf("update %d has the rules %v, want %s", i+1, got, want)
		}
		if got := ruleAt(rs[i], "diff", "c", "Page"); !slices.Equal(got, []string{"c0"}) {
			t.Errorf("update %d has the rules %v, want c0", i+1, got)
		}
		if why := decisions(rs[i], "diff", "c")[0].Because; strings.Contains(why, "no copy") != (i == 0) {
			t.Errorf("update %d has the reason %q", i+1, why)
		}
	}
	if all := data[inspect.MessageData](t, rs[1], "encode").Bytes; *rs[1].Unchanged.Value < all*3/4 {
		t.Errorf("the full page came again, and %d of %d bytes did not change", *rs[1].Unchanged.Value, all)
	}
	if len(complete) != 8 || complete[1] != "Core sent no message." || complete[0] != "The app sends its updates itself, so no browser answers." {
		t.Errorf("OnRecord got %q", complete)
	}
}

// answerTo is what the client sends after an update, with the page after it.
func answerTo(number uint64, after string) string {
	return fmt.Sprintf(`{"action":"__inspect__","data":{"number":%d,"page":"p1","after":%q,"rules":{"z":[{"rule":"z7","at":"Page","applied":true}]}}}`, number, after)
}

func numberOf(t testing.TB, message string) uint64 {
	t.Helper()
	var m struct{ Number uint64 }
	if err := json.Unmarshal([]byte(message), &m); err != nil {
		t.Fatalf("%v: %s", err, message)
	}
	return m.Number
}

func answerHTTP(t *testing.T, client *http.Client, url string, reply []byte) {
	t.Helper()
	postAnswer(t, client, url, answerTo(numberOf(t, string(reply)), "x"))
}

func postAnswer(t *testing.T, client *http.Client, url, answer string) {
	t.Helper()
	req, err := http.NewRequest("POST", url, strings.NewReader(answer))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Lvt-Inspect", "1")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatal(resp.Status)
	}
}

// TestInspectHTTP records the updates of a client without a WebSocket.
func TestInspectHTTP(t *testing.T) {
	rec := inspect.NewRecorder(inspect.Info{}, nil)
	tmpl, err := New("page", WithParseFS(fstest.MapFS{"page.tmpl": {Data: []byte(inspectTemplate)}}, "page.tmpl"), WithWebSocketDisabled(), WithInspect(rec))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(tmpl.Handle(&inspectCtrl{}, AsState(&inspectState{Title: "Today"})))
	defer srv.Close()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar}
	send := func(method, contentType, body string) string {
		t.Helper()
		req, err := http.NewRequest(method, srv.URL, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Origin", srv.URL)
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		b, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: %s, %v", resp.Status, b, err)
		}
		answerHTTP(t, client, srv.URL, b)
		return strings.TrimSuffix(string(b), "\n")
	}
	var form bytes.Buffer
	w := multipart.NewWriter(&form)
	_ = w.WriteField("lvt-action", "add")
	_ = w.WriteField("text", "from multipart")
	_ = w.Close()

	const json1 = `{"action":"add","data":{"text":"from JSON"}}`
	form2 := url.Values{"lvt-action": {"add"}, "text": {"from a form"}}.Encode()
	sent := []string{
		send("GET", "", ""),
		send("POST", "application/json", json1),
		send("POST", "application/x-www-form-urlencoded", form2),
		send("POST", w.FormDataContentType(), form.String()),
	}
	for i, r := range records(t, rec, 4) {
		down := data[inspect.WireData](t, r, "down")
		if down.Transport != "http" || down.Message != sent[i] || down.Bytes != len(sent[i]) || r.Connection != 0 {
			t.Errorf("update %d: the server sent %s, and the record has %+v", i+1, sent[i], down)
		}
		if !strings.HasSuffix(sent[i], `,"number":`+jsonOf(t, r.ID)+`}`) || *r.Number.Value != int(r.ID) {
			t.Errorf("update %d has the number %v in %s", i+1, *r.Number.Value, sent[i])
		}
		if i == 0 {
			if !r.Stages["up"].Data.None {
				t.Error("the first page has a message of the browser")
			}
			continue
		}
		up, click := data[inspect.WireData](t, r, "up"), data[inspect.ClickData](t, r, "click")
		want := []string{"", json1, form2, ""}[i]
		if up.Transport != "http" || up.Message != want || up.Bytes != []int{0, len(json1), len(form2), form.Len()}[i] {
			t.Errorf("update %d: the browser sent %q, and the record has %+v", i+1, want, up)
		}
		if text, _ := click.Data.(map[string]any)["text"].(string); click.Action != "add" || !strings.HasPrefix(text, "from ") {
			t.Errorf("update %d has the click %+v", i+1, click)
		}
	}
}

func jsonOf(t testing.TB, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestInspectHTTPKeepsLimits: the copy of a message for the record changes no
// limit of the app and no error.
func TestInspectHTTPKeepsLimits(t *testing.T) {
	for _, on := range []bool{false, true} {
		opts := []Option{WithParseFS(fstest.MapFS{"page.tmpl": {Data: []byte(inspectTemplate)}}, "page.tmpl"), WithWebSocketDisabled()}
		if on {
			opts = append(opts, WithInspect(inspect.NewRecorder(inspect.Info{}, nil)))
		}
		tmpl, err := New("page", opts...)
		if err != nil {
			t.Fatal(err)
		}
		h := tmpl.Handle(&inspectCtrl{}, AsState(&inspectState{Title: "Today"}))
		post := func(contentType string, body io.Reader) int {
			t.Helper()
			r := httptest.NewRequest("POST", "http://localhost/", nil)
			r.Body = nil
			w := httptest.NewRecorder()
			if body != nil { // net/http has a limit of 10 MB for a form, but not when the app has its own
				r.Body = http.MaxBytesReader(w, io.NopCloser(body), 20<<20)
			}
			r.Header.Set("Content-Type", contentType)
			r.Header.Set("Accept", "application/json")
			h.ServeHTTP(w, r)
			return w.Code
		}
		large := "lvt-action=clear&other=" + strings.Repeat("x", 11<<20)
		if code := post("application/x-www-form-urlencoded", strings.NewReader(large)); code != http.StatusOK {
			t.Errorf("WithInspect %v: a form of 11 MB gives %d", on, code)
		}
		if code := post("application/x-www-form-urlencoded", nil); code != http.StatusBadRequest {
			t.Errorf("WithInspect %v: a form without a body gives %d", on, code)
		}
	}
}

// TestInspectHTTPUpload records the message at the end of an upload over HTTP.
func TestInspectHTTPUpload(t *testing.T) {
	rec := inspect.NewRecorder(inspect.Info{}, nil)
	srv, cookies := newDirectServer(t, &directController{}, WithInspect(rec))
	const raw = `{"action":"upload_complete","upload_name":"avatar","entries":[{"client_name":"a.png","type":"image/png","size":1,"ref":"https://cdn.example/a.png"}]}`
	resp := postUpload(t, srv.URL, "complete", raw, cookies)
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatal(resp.Status)
	}
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	jar, _ := cookiejar.New(nil)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	jar.SetCookies(u, cookies)
	answerHTTP(t, &http.Client{Jar: jar}, srv.URL, b)
	r := records(t, rec, 1)[0]
	if up := data[inspect.WireData](t, r, "up"); up.Message != raw || up.Bytes != len(raw) {
		t.Errorf("the record has the message %+v", up)
	}
}

// TestInspectNoChangeKeepsTheNewTree: when Diff misses a change, Build must show
// the new tree, and Retain the old copy.
func TestInspectNoChangeKeepsTheNewTree(t *testing.T) {
	tr := newTrace(inspect.NewRecorder(inspect.Info{}, nil), "", "x")
	tr.noChange(&treeNode{Statics: []string{"new"}})
	tr.trees(nil, json.RawMessage(`{"s":["old"]}`), &treeNode{Statics: []string{"old"}})
	if b, k := data[inspect.BuildData](t, tr.r, "build"), data[inspect.RetainData](t, tr.r, "retain"); string(b.Tree) != `{"s":["new"]}` || string(k.Tree) != `{"s":["old"]}` {
		t.Errorf("Build has %s, and Retain has %s", b.Tree, k.Tree)
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(b []byte) (int, error) { return f(b) }

// TestInspectSlowSend: 100 other updates end during one send. The slow update
// still gets its call of OnRecord.
func TestInspectSlowSend(t *testing.T) {
	rec := inspect.NewRecorder(inspect.Info{}, nil)
	calls := 0
	rec.OnRecord(func(inspect.Record) { calls++ })
	app := func() *Template {
		return Must(Must(New("page", WithInspect(rec))).Parse(`<p>{{.}}</p>`))
	}
	err := app().ExecuteUpdates(writerFunc(func(b []byte) (int, error) {
		other := app()
		for i := range 100 {
			if err := other.ExecuteUpdates(io.Discard, i); err != nil {
				return 0, err
			}
		}
		return len(b), nil
	}), "slow")
	if err != nil {
		t.Fatal(err)
	}
	if calls != 101 || len(rec.Records()) != 100 {
		t.Errorf("%d calls of OnRecord and %d records", calls, len(rec.Records()))
	}
}

// TestInspectRecordBeforeSend: when the browser has a message, the record is
// there, so its answer finds it.
func TestInspectRecordBeforeSend(t *testing.T) {
	rec, ctrl := inspect.NewRecorder(inspect.Info{}, nil), &inspectCtrl{}
	frames, _ := dialInspectApp(t, ctrl, WithInspect(rec))
	waitFrame(t, frames)
	conn := ctrl.h.registry.GetAll()[0]
	for i := range 100 {
		sent := make(chan error, 1)
		go func() { sent <- ctrl.h.sendUpdate(conn, inspectState{Title: strings.Repeat("x", i)}, nil) }()
		var msg struct{ Number uint64 }
		if err := json.Unmarshal([]byte(waitFrame(t, frames)), &msg); err != nil {
			t.Fatal(err)
		}
		found := rec.Change(msg.Number, func(*inspect.Record) {}) ||
			slices.ContainsFunc(rec.Records(), func(r inspect.Record) bool { return r.ID == msg.Number })
		if !found {
			t.Fatalf("the browser has update %d, and there is no record of it", msg.Number)
		}
		if err := <-sent; err != nil {
			t.Fatal(err)
		}
	}

	// The same without a race: look during the send.
	last := rec.NextID()
	err := Must(Must(New("page", WithInspect(rec))).Parse(`<p>{{.}}</p>`)).ExecuteUpdates(writerFunc(func(b []byte) (int, error) {
		if !rec.Change(last+1, func(*inspect.Record) {}) {
			t.Error("the record comes after the send")
		}
		return len(b), nil
	}), "x")
	if err != nil {
		t.Fatal(err)
	}
}

// verdictOf waits for one record.
func verdictOf(t *testing.T, done <-chan inspect.Record) string {
	t.Helper()
	select {
	case r := <-done:
		if r.Verdict.Value == nil {
			return r.Note
		}
		if *r.Verdict.Value == inspect.VerdictWrong {
			t.Logf("%+v", r.Differences)
		}
		return *r.Verdict.Value
	case <-time.After(5 * time.Second):
		t.Fatal("no record")
		return ""
	}
}

// TestInspectBrowserAnswer sends answers as a browser does.
func TestInspectBrowserAnswer(t *testing.T) {
	const first = `<h1>Today</h1><p>2 to do</p><ul><li data-key="1" data-id="1" lvt-on:click="toggle">Write docs</li><li data-key="2" data-id="2" lvt-on:click="toggle">Review PR</li></ul><form name="add"><input name="text"><button>Add</button></form><button name="tidy">Clear done and sort</button><button name="clear">Remove all</button>`
	newRecorder := func() (*inspect.Recorder, chan inspect.Record) {
		rec, done := inspect.NewRecorder(inspect.Info{}, nil), make(chan inspect.Record, 100)
		rec.OnRecord(func(r inspect.Record) { done <- r })
		return rec, done
	}

	t.Run("websocket", func(t *testing.T) {
		rec, done := newRecorder()
		// One message in one second: the answers must not count.
		frames, ws := dialInspectApp(t, &inspectCtrl{}, WithInspect(rec), WithMessageRateLimit(1, 1))
		one := waitFrame(t, frames)
		_, other := dialInspectApp(t, &inspectCtrl{}, WithInspect(rec))
		sendText(t, other, answerTo(numberOf(t, one), "from another connection"))
		sendText(t, ws, answerTo(numberOf(t, one)+1000, first))
		sendText(t, ws, strings.Replace(answerTo(numberOf(t, one), first), "z7", "z99", 1))
		time.Sleep(50 * time.Millisecond)
		if len(done) != 0 {
			t.Fatalf("a wrong answer completed a record: %+v", <-done)
		}
		for range 20 {
			sendText(t, ws, answerTo(numberOf(t, one), first))
		}
		if v := verdictOf(t, done); v != inspect.VerdictCorrect {
			t.Errorf("the first page is %q", v)
		}
		sendText(t, ws, `{"action":"clear"}`)
		two := waitFrame(t, frames)
		if strings.Contains(two, "_rate_limit") {
			t.Fatal("the answers stop the click of the user")
		}
		sendText(t, ws, answerTo(numberOf(t, two), first))
		if v := verdictOf(t, done); v != inspect.VerdictWrong {
			t.Errorf("a page that did not change is %q", v)
		}
	})

	t.Run("http", func(t *testing.T) {
		rec, done := newRecorder()
		tmpl := Must(New("page", WithParseFS(fstest.MapFS{"page.tmpl": {Data: []byte(inspectTemplate)}}, "page.tmpl"), WithWebSocketDisabled(), WithInspect(rec)))
		srv := httptest.NewServer(tmpl.Handle(&inspectCtrl{}, AsState(&inspectState{Title: "Today", Todos: []inspectTodo{{1, "Write docs", false}, {2, "Review PR", false}}})))
		defer srv.Close()
		get := func(client *http.Client) uint64 {
			req, _ := http.NewRequest("GET", srv.URL, nil)
			req.Header.Set("Accept", "application/json")
			resp, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = resp.Body.Close() }()
			b, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatal(err)
			}
			return numberOf(t, string(b))
		}
		var clients [2]*http.Client
		for i := range clients {
			jar, err := cookiejar.New(nil)
			if err != nil {
				t.Fatal(err)
			}
			clients[i] = &http.Client{Jar: jar}
		}
		n := get(clients[0])
		get(clients[1])
		postAnswer(t, clients[1], srv.URL, answerTo(n, first))
		postAnswer(t, clients[0], srv.URL+"/other", answerTo(n, first))
		time.Sleep(50 * time.Millisecond)
		if len(done) != 0 {
			t.Fatal("another session or path completed a record")
		}
		postAnswer(t, clients[0], srv.URL, answerTo(n, first))
		if v := verdictOf(t, done); v != inspect.VerdictCorrect {
			t.Errorf("the first page is %q", v)
		}
	})

	t.Run("the connection closes", func(t *testing.T) {
		rec, done := newRecorder()
		frames, ws := dialInspectApp(t, &inspectCtrl{}, WithInspect(rec))
		waitFrame(t, frames)
		_ = ws.Close()
		if v := verdictOf(t, done); !strings.Contains(v, "closed") {
			t.Errorf("the record says %q", v)
		}
	})
}

// TestInspectAtTheSameTime has two browsers that click and answer, pushes from
// the server, and readers of the API. It is for go test -race.
func TestInspectAtTheSameTime(t *testing.T) {
	rec, ctrl := inspect.NewRecorder(inspect.Info{}, nil), &inspectCtrl{}
	var mu sync.Mutex
	done := map[uint64]int{}
	rec.OnRecord(func(r inspect.Record) {
		mu.Lock()
		defer mu.Unlock()
		done[r.ID]++
		_ = inspect.WriteText(io.Discard, inspect.Stages(), r, true)
	})
	const clicks = 15
	var wg sync.WaitGroup
	numbers := make(chan uint64, 1000)
	browser := func(frames <-chan string, ws *websocket.Conn, h *liveHandler) {
		next := func() {
			n := numberOf(t, waitFrame(t, frames))
			numbers <- n
			sendText(t, ws, answerTo(n, "x"))
		}
		next()
		conn := h.registry.GetAll()[0]
		for range clicks {
			sendText(t, ws, `{"action":"add","data":{"text":"a"}}`)
			next()
			pushed := make(chan error, 1)
			go func() { pushed <- h.sendUpdate(conn, inspectState{Title: "pushed"}, nil) }()
			next()
			if err := <-pushed; err != nil {
				t.Error(err)
			}
		}
	}
	for range 2 {
		c := *ctrl
		frames, ws := dialInspectApp(t, &c, WithInspect(rec), WithMessageRateLimit(1000, 1000))
		wg.Go(func() { browser(frames, ws, c.h) })
	}
	stop := make(chan struct{})
	var readers sync.WaitGroup
	for range 2 {
		readers.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
				}
				for _, r := range rec.Records() {
					w := httptest.NewRecorder()
					req := httptest.NewRequest("GET", fmt.Sprintf("/updates/%d", r.ID), nil)
					req.Host = "localhost"
					rec.ServeHTTP(w, req)
				}
			}
		})
	}
	wg.Wait()
	close(numbers)
	const want = 2 * (1 + 2*clicks)
	for deadline := time.Now().Add(5 * time.Second); len(rec.Records()) < want && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
	}
	close(stop)
	readers.Wait()
	mu.Lock()
	defer mu.Unlock()
	for n := range numbers {
		if done[n] != 1 {
			t.Errorf("update %d has %d records", n, done[n])
		}
		delete(done, n)
	}
	if len(done) != 0 || len(rec.Records()) != want {
		t.Errorf("%d records, and %d that no browser got", len(rec.Records()), len(done))
	}
}
