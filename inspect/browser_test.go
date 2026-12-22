package inspect

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// answerTo is a correct answer of a browser to an update.
func answerTo(number uint64) string {
	return fmt.Sprintf(`{"action":"__inspect__","data":{"number":%d,"page":"p1","before":"<p>a</p>","after":"<p>b</p>",
		"patch":[{"type":"characterData","target":"p","added":[],"removed":[]}],
		"rules":{"y":[],"z":[{"rule":"z3","at":"Page","applied":true,"because":""}]},"kept":[]}}`, number)
}

// started is a recorder with one update that waits for the browser "a".
func started(t *testing.T, r Record) (rec *Recorder, id uint64, done chan Record) {
	t.Helper()
	rec = NewRecorder(Info{}, nil)
	rec.SetCompare(func(correct, after string, _ []Kept) (d []Difference) {
		if correct != after {
			for range 5 {
				d = append(d, Difference{Path: "p", Kind: "text"})
			}
		}
		return d
	})
	done = make(chan Record, 10)
	rec.OnRecord(func(r Record) { done <- r })
	r.ID = rec.NextID()
	rec.Start(r, "a")
	return rec, r.ID, done
}

func complete(t *testing.T, done chan Record) Record {
	t.Helper()
	select {
	case r := <-done:
		return r
	case <-time.After(5 * time.Second):
		t.Fatal("the record is not complete")
		return Record{}
	}
}

func correctPage(page string, sizes ...int) Record {
	r := Record{Correct: Part[string]{Source: SourceCore, Value: &page}}
	if len(sizes) == 2 { // all, and unchanged
		r.Sizes.Value, r.Unchanged.Value = &[]Size{{Bytes: sizes[0]}}, &sizes[1]
	}
	return r
}

func TestAnswer(t *testing.T) {
	for _, first := range []string{"answer", "send"} { // the browser can be faster than the end of the send
		rec, id, done := started(t, correctPage("<p>b</p>", 100, 50))
		if first == "answer" {
			rec.Answer("a", []byte(answerTo(id)))
			time.Sleep(10 * time.Millisecond)
			if len(rec.Records()) != 0 {
				t.Error("the record is complete before the end of the send")
			}
			rec.Sent(id)
		} else {
			rec.Sent(id)
			rec.Answer("a", []byte(answerTo(id)))
		}
		r := complete(t, done)
		if *r.Verdict.Value != VerdictCorrect || r.Verdict.Source != SourceCore || *r.Before.Value != "<p>a</p>" || *r.After.Value != "<p>b</p>" || r.After.Source != SourceClient {
			t.Errorf("%s first: %+v", first, r)
		}
		patch := r.Stages["patch"]
		z := *patch.Rules["z"].Value
		if string(*patch.Data.Value) != `{"Changes":[{"type":"characterData","target":"p","added":[],"removed":[]}]}` || !patch.Rules["y"].None || z[0].Rule != "z3" || z[0].Code.Func != "updateDOM" {
			t.Errorf("%s first, the patch is %s, and %+v", first, *patch.Data.Value, patch.Rules)
		}
	}
}

func TestVerdict(t *testing.T) {
	answered := func(r Record, change func(string) string) Record {
		rec, id, done := started(t, r)
		rec.Sent(id)
		rec.Answer("a", []byte(change(answerTo(id))))
		return complete(t, done)
	}
	same := func(s string) string { return s }
	if r := answered(correctPage("<p>x</p>"), same); *r.Verdict.Value != VerdictWrong || len(r.Differences) != 3 {
		t.Errorf("another page: %+v", r)
	}
	if r := answered(correctPage("<p>b</p>", 100, 51), same); *r.Verdict.Value != VerdictTooLarge {
		t.Errorf("51 of 100 bytes did not change: %+v", r)
	}
	if r := answered(Record{}, same); !r.Verdict.None || r.Note == "" {
		t.Errorf("no correct page: %+v", r)
	}
	if r := answered(correctPage("<p>x</p>"), func(s string) string { return strings.Replace(s, "z3", "z2", 1) }); !r.Verdict.None || !strings.Contains(r.Note, "suggestions") {
		t.Errorf("the browser waits: %+v", r)
	}
}

// TestAnswerIsRefused: a user of the app can send anything.
func TestAnswerIsRefused(t *testing.T) {
	rec, id, done := started(t, correctPage("<p>b</p>"))
	rec.Sent(id)
	good := answerTo(id)
	with := func(old, new string) string {
		t.Helper()
		if !strings.Contains(good, old) {
			t.Fatalf("%q is not in the answer", old)
		}
		return strings.Replace(good, old, new, 1)
	}
	rec.Answer("b", []byte(good))
	rec.Answer("", []byte(good))
	for _, bad := range []string{
		`{`, `{"data":{}}`, answerTo(id + 1000),
		with(`"z3"`, `"y4"`), with(`"z3"`, `"nope"`), with(`"y":[]`, `"p":[]`), with(`"Page"`, `"page"`), with(`"Page"`, "\"2[\\\"a\\\"] \x1b\""),
		with(`"p1"`, `""`), with(`"p1"`, `"`+strings.Repeat("a", 33)+`"`), with(`"because":""`, `"because":"`+strings.Repeat("a", 1001)+`"`),
		with(`"kept":[]`, `"kept":[{"path":"p","because":"other"}]`), with(`"<p>b</p>"`, `"`+strings.Repeat("a", MaxAnswer)+`"`),
		with(`"kept":[]`, `"kept":[`+strings.Repeat(`{"path":"p","because":"focus"},`, maxPlaces)+`{"path":"p","because":"focus"}]`),
	} {
		rec.Answer("a", []byte(bad))
		for rec.busy() {
			time.Sleep(time.Millisecond)
		}
		if n := len(rec.Records()); n != 0 {
			t.Fatalf("this answer changed a record: %.200s", bad)
		}
	}
	rec.Answer("a", []byte(good))
	r := complete(t, done)
	rec.Answer("a", []byte(with("<p>b</p>", "<p>again</p>")))
	for rec.busy() {
		time.Sleep(time.Millisecond)
	}
	if all := rec.Records(); len(all) != 1 || *all[0].After.Value != *r.After.Value {
		t.Errorf("a second answer changed the record: %+v", all)
	}
}

func (rec *Recorder) busy() bool {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	return rec.working
}

func TestNoAnswer(t *testing.T) {
	defer func(d time.Duration) { answerTime = d }(answerTime)
	answerTime = 20 * time.Millisecond
	rec, id, done := started(t, correctPage("<p>b</p>"))
	rec.Sent(id)
	if r := complete(t, done); !r.Verdict.None || !strings.Contains(r.Note, "did not answer") {
		t.Errorf("%+v", r)
	}
	answerTime = time.Hour
	rec, id, done = started(t, correctPage("<p>b</p>"))
	other := rec.NextID()
	rec.Start(Record{ID: other}, "b")
	rec.Sent(other)
	rec.Sent(id)
	rec.Gone("a")
	if r := complete(t, done); r.ID != id || !r.Verdict.None || !strings.Contains(r.Note, "closed") {
		t.Errorf("%+v", r)
	}
	if n := len(rec.Records()); n != 1 {
		t.Errorf("%d records are complete, want 1", n)
	}
	// The answer came before the connection closed.
	rec, id, done = started(t, correctPage("<p>b</p>"))
	rec.Sent(id)
	rec.Answer("a", []byte(answerTo(id)))
	rec.Gone("a")
	if r := complete(t, done); r.Verdict.Value == nil {
		t.Errorf("%+v", r)
	}
	// The connection closes during the send.
	rec, id, done = started(t, correctPage("<p>b</p>"))
	rec.Gone("a")
	for rec.busy() {
		time.Sleep(time.Millisecond)
	}
	rec.Sent(id)
	complete(t, done)
}

// TestPageBefore: the client sends the page before only the first time.
func TestPageBefore(t *testing.T) {
	rec, id, done := started(t, Record{})
	send := func(id, last uint64, page string) Record {
		b, err := json.Marshal(map[string]any{"action": "__inspect__", "data": map[string]any{"number": id, "page": page, "last": last, "after": fmt.Sprint("page ", id)}})
		if err != nil {
			t.Fatal(err)
		}
		rec.Sent(id)
		rec.Answer("a", b)
		return complete(t, done)
	}
	next := func() uint64 {
		id := rec.NextID()
		rec.Start(Record{ID: id}, "a")
		return id
	}
	if r := send(id, 0, "p1"); !r.Before.None {
		t.Errorf("the first answer: %+v", r.Before)
	}
	id2 := next()
	if r := send(id2, id, "p1"); r.Before.Value == nil || *r.Before.Value != fmt.Sprint("page ", id) {
		t.Errorf("the second answer: %+v", r.Before)
	}
	id3, id4 := next(), next()
	if r := send(id4, id3, "p1"); !r.Before.None { // the answer to id3 is lost
		t.Errorf("after a lost answer: %+v", r.Before)
	}
	if r := send(next(), id4, "p2"); !r.Before.None {
		t.Errorf("another page: %+v", r.Before)
	}
	for i := range maxRecords + 20 {
		send(next(), 0, fmt.Sprint("q", i))
	}
	if len(rec.pages) != maxRecords {
		t.Errorf("the recorder keeps %d pages", len(rec.pages))
	}
}

// TestAnswerTakesPart fills all lines that the browser fills.
func TestAnswerTakesPart(t *testing.T) {
	rec, id, done := started(t, correctPage("<p>b</p>"))
	rec.Sent(id)
	rec.Answer("a", []byte(answerTo(id)))
	r := complete(t, done)
	var fromBrowser []string
	for _, l := range Lines() {
		if l.Milestone == "M2" && strings.Contains(l.Name, "patch") || slices.Contains([]string{"page before", "page after", "verdict"}, l.Name) {
			fromBrowser = append(fromBrowser, l.Name)
		}
	}
	if len(fromBrowser) != 6 {
		t.Fatalf("%d lines: %v", len(fromBrowser), fromBrowser)
	}
	if r.Before.Source == "" || r.After.Source == "" || r.Verdict.Source == "" || len(r.Stages["patch"].Rules) != 2 || r.Stages["patch"].Data.Source == "" {
		t.Errorf("a line has no value: %+v", r)
	}
}
