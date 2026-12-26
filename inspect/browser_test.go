package inspect

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// answerTo is a correct answer of a browser to an update.
func answerTo(number uint64) string {
	return fmt.Sprintf(`{"action":"__inspect__","data":{"number":%d,"page":"p1","before":"<p>a</p>","after":"<p>b</p>",
		"changes":{"0":"b"},"treeBefore":{"0":"a"},"tree":{"0":"b"},"patch":[{"type":"characterData","target":"p","added":[],"removed":[]}],
		"rules":{"o":[{"rule":"o5","at":"Page","applied":true,"because":"It is a page."}],"u":[{"rule":"u2","at":"0","applied":true,"because":""}],"v":[],"y":[],"z":[{"rule":"z3","at":"Page","applied":true,"because":""}]},"kept":[]}}`, number)
}

// started is a recorder with one update that waits for the browser "a".
func started(t *testing.T, r Record) (rec *Recorder, id uint64, done chan Record) {
	t.Helper()
	rec = NewRecorder(Info{}, nil)
	rec.SetCompare(func(correct, after string, _ []Kept) (d []Difference, err error) {
		if after == "too deep" {
			return nil, errors.New("it is too deep")
		}
		if correct != after {
			for range 5 {
				d = append(d, Difference{Path: "p", Kind: "text"})
			}
		}
		return d, nil
	})
	rec.SetCompareTrees(func(got, want json.RawMessage) Check { return Check{OK: string(got) == string(want), At: "0"} })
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
	built := json.RawMessage(`{"Tree":{"0":"b"}}`)
	r := Record{Correct: Part[string]{Source: SourceCore, Value: &page}, Fault: Part[Cause]{Source: SourceCore, None: true},
		Stages: map[string]Stage{"build": {Data: Part[json.RawMessage]{Source: SourceCore, Value: &built}}}}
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
		decode := r.Stages["decode"]
		if o := *decode.Rules["o"].Value; string(*decode.Data.Value) != `{"Changes":{"0":"b"}}` || o[0].Rule != "o5" || o[0].Code.Func != "decode" {
			t.Errorf("%s first, decode gave %s, and %+v", first, *decode.Data.Value, decode.Rules)
		}
		merge := r.Stages["merge"]
		if u := *merge.Rules["u"].Value; string(*merge.Data.Value) != `{"Before":{"0":"a"},"After":{"0":"b"}}` || u[0].Code.Func != "inFull" || !merge.Rules["v"].None || !merge.Check.Value.OK {
			t.Errorf("%s first, merge gave %s, and %+v", first, *merge.Data.Value, merge)
		}
	}
}

// TestAnswerWithRulesOfTheClick: the record has the data of Click from core, and the rules
// from the browser.
func TestAnswerWithRulesOfTheClick(t *testing.T) {
	update := correctPage("<p>b</p>")
	click := json.RawMessage(`{"Action":"add","Data":{}}`)
	update.Stages["click"] = Stage{Data: Part[json.RawMessage]{Source: SourceCore, Value: &click}}
	update.Stages["up"] = Stage{Data: Part[json.RawMessage]{Source: SourceCore, Value: &click}}
	rules := func(e string) string {
		return `"rules":{"e":[{"rule":"e4","at":"` + e + `","applied":true,"because":"The form has the name add."}],"g":[{"rule":"g9","at":"Page","applied":true}],"s":[{"rule":"s3","at":"Page","applied":true}],`
	}

	rec, id, done := started(t, update)
	rec.Sent(id)
	rec.Answer("a", []byte(strings.Replace(answerTo(id), `"rules":{`, rules("<form>"), 1)))
	for rec.busy() {
		time.Sleep(time.Millisecond)
	}
	if n := len(rec.Records()); n != 0 {
		t.Fatal("a rule at a place that is no element changed a record")
	}
	rec.Answer("a", []byte(strings.Replace(answerTo(id), `"rules":{`, rules("form"), 1)))
	r := complete(t, done)
	for stage, lists := range map[string][]string{"click": {"e", "g"}, "up": {"s"}} {
		s := r.Stages[stage]
		if s.Data.Source != SourceCore || s.Data.Value == nil {
			t.Errorf("%s has the data %+v, want the one from core", stage, s.Data)
		}
		for _, l := range lists {
			if p := s.Rules[l]; p.Source != SourceClient || p.Value == nil || (*p.Value)[0].Code.File == "" {
				t.Errorf("list %s is %+v", l, p)
			}
		}
	}
	if e := (*r.Stages["click"].Rules["e"].Value)[0]; e.Rule != "e4" || e.At != "form" {
		t.Errorf("the rule is %+v", e)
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
	wrongTree := func(s string) string { return strings.Replace(s, `"tree":{"0":"b"}`, `"tree":{"0":"x"}`, 1) }
	if r := answered(correctPage("<p>x</p>"), wrongTree); r.Fault.Value == nil || r.Fault.Value.Stage != "merge" || r.Stages["merge"].Check.Value.OK {
		t.Errorf("the tree of the browser is wrong: %+v", r)
	}
	bad := correctPage("<p>x</p>")
	bad.Stages["diff"] = Stage{Check: Part[Check]{Source: SourceCore, Value: &Check{}}}
	bad.Fault = Part[Cause]{Source: SourceCore, Value: &Cause{Stage: "diff"}}
	if r := answered(bad, wrongTree); r.Fault.Value.Stage != "diff" || r.Stages["merge"].Check.Value.Follows != "diff" {
		t.Errorf("the message was wrong already: %+v", r)
	}
	failed := func(s string) string {
		return strings.Replace(s, `"kept":[]`, `"failed":{"stage":"patch","because":"no parent"}`, 1)
	}
	if r := answered(correctPage("<p>x</p>"), failed); r.Fault.Value == nil || *r.Fault.Value != (Cause{Stage: "patch", Because: "no parent"}) || !strings.Contains(r.Note, "asked for the full page") {
		t.Errorf("Patch failed: %+v", r)
	}
	if r := answered(correctPage("<p>x</p>"), same); r.Fault.None || r.Fault.Value != nil {
		t.Errorf("a wrong page has no known reason: %+v", r.Fault)
	}
	if r := answered(Record{}, same); !r.Verdict.None || r.Note == "" {
		t.Errorf("no correct page: %+v", r)
	}
	for from, note := range map[string]string{`<p>b</p>`: "it is too deep", `"after"`: "larger than 8 MiB"} {
		to := map[string]string{`<p>b</p>`: "too deep", `"after"`: `"none":"size","x"`}[from]
		if r := answered(correctPage("<p>b</p>"), func(s string) string { return strings.Replace(s, from, to, 1) }); !r.Verdict.None || !strings.Contains(r.Note, note) {
			t.Errorf("%s: %+v", note, r)
		}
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
		with(`"z3"`, `"y4"`), with(`"z3"`, `"nope"`), with(`"y":[]`, `"p":[]`), with(`"o5"`, `"z3"`), with(`{"0":"b"}`, `["b"]`), with(`"tree":{"0":"b"}`, `"tree":["b"]`), with(`"kept":[]`, `"failed":{"stage":"diff","because":""}`), with(`"kept":[]`, `"failed":{"stage":"patch","because":"`+strings.Repeat("a", maxText+1)+`"}`), with(`"Page"`, `"page"`), with(`"Page"`, "\"2[\\\"a\\\"] \x1b\""),
		with(`"p1"`, `""`), with(`"p1"`, `"`+strings.Repeat("a", 33)+`"`), with(`"because":""`, `"because":"`+strings.Repeat("a", maxText+1)+`"`), with(`"kept":[]`, `"none":"other"`), with(`"kept":[]`, `"kept":"p"`),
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
	return len(rec.browsers) > 0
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
	for i := range 20 {
		send(next(), 0, fmt.Sprint("q", i))
	}
	if len(rec.pages) != 4 {
		t.Errorf("the recorder keeps %d pages of one browser, want 4", len(rec.pages))
	}
}

// TestAnswerMemory: a browser that sends large answers must not fill the memory,
// also when it sends them for a log that keeps no record.
func TestAnswerMemory(t *testing.T) {
	large := strings.Repeat("a", 7<<20)
	for name, rec := range map[string]*Recorder{"recorder": NewRecorder(Info{}, nil), "log": NewLog(io.Discard, true)} {
		done := make(chan Record, 1)
		rec.OnRecord(func(r Record) { done <- r })
		for i := range 12 {
			from, id := fmt.Sprint("browser ", i), rec.NextID()
			rec.Start(Record{ID: id}, from)
			rec.Sent(id)
			rec.Answer(from, []byte(strings.Replace(answerTo(id), "<p>b</p>", large, 1)))
			if r := complete(t, done); len(*r.After.Value) != len(large) {
				t.Fatal("the answer is refused")
			}
		}
		pages := 0
		for _, p := range rec.pages {
			pages += len(p.after)
		}
		if most := map[string]int{"recorder": maxPages, "log": 0}[name]; pages > most {
			t.Errorf("the %s keeps %d bytes of pages, want at most %d", name, pages, most)
		}
		if rec.bytes > maxBytes || name == "log" && len(rec.Records()) != 0 {
			t.Errorf("the %s keeps %d records with %d bytes", name, len(rec.Records()), rec.bytes)
		}
	}

	// A long list stops early, and a browser without an update gets no turn.
	rec, id, _ := started(t, Record{})
	rec.Sent(id)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	rec.readAnswer("a", []byte(strings.Replace(answerTo(id), `"kept":[]`, `"kept":[`+strings.Repeat("{},", 2_000_000)+`{}]`, 1)))
	runtime.ReadMemStats(&after)
	if used := (after.TotalAlloc - before.TotalAlloc) >> 20; used > 100 {
		t.Errorf("a list with 2,000,000 places used %d MiB", used)
	}
	rec.Answer("b", []byte(answerTo(id)))
	if rec.busy() {
		t.Error("an answer of a browser that has no update is read")
	}
}

// TestAnswerSequences calls the functions of a record in each random sequence.
// Each record must be complete one time, and one with an answer keeps it.
func TestAnswerSequences(t *testing.T) {
	defer func(d time.Duration) { answerTime = d }(answerTime)
	answerTime = time.Millisecond
	rec := NewRecorder(Info{}, nil)
	rec.SetCompare(func(string, string, []Kept) ([]Difference, error) { return nil, nil })
	var mu sync.Mutex
	done := map[uint64]int{}
	rec.OnRecord(func(r Record) {
		mu.Lock()
		defer mu.Unlock()
		done[r.ID]++
		if (r.After.Value != nil) == r.Verdict.None {
			t.Errorf("a record has a page and no verdict, or the reverse: %+v", r)
		}
	})
	const each = 200
	var wg sync.WaitGroup
	for b := range 6 {
		wg.Go(func() {
			from, random := fmt.Sprint("browser ", b), rand.New(rand.NewPCG(uint64(b), 1))
			for range each {
				id := rec.NextID()
				rec.Start(correctPageRecord(id), from)
				steps := []func(){
					func() { rec.Sent(id) }, func() { rec.Answer(from, []byte(answerTo(id))) }, func() { rec.Answer(from, []byte(answerTo(id))) },
					func() { rec.NoAnswer(id, "not sent") }, func() { time.Sleep(time.Duration(random.IntN(1500)) * time.Microsecond) },
				}
				if random.IntN(10) == 0 {
					steps = append(steps, func() { rec.Gone(from) })
				}
				random.Shuffle(len(steps), func(i, j int) { steps[i], steps[j] = steps[j], steps[i] })
				for _, step := range steps[:1+random.IntN(len(steps))] {
					step()
				}
				rec.Sent(id)
			}
		})
	}
	wg.Wait()
	time.Sleep(20 * time.Millisecond)
	for rec.busy() {
		time.Sleep(time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(done) != 6*each {
		t.Errorf("%d records are complete, want %d", len(done), 6*each)
	}
	for id, n := range done {
		if n != 1 {
			t.Errorf("update %d is complete %d times", id, n)
		}
	}
	if len(rec.started) != 0 {
		t.Errorf("%d records still wait", len(rec.started))
	}
}

func correctPageRecord(id uint64) Record {
	r := correctPage("<p>b</p>")
	r.ID = id
	return r
}

// TestAnswerOfALongList has the most that the client sends of each list.
func TestAnswerOfALongList(t *testing.T) {
	rec, id, done := started(t, correctPage("<p>b</p>"))
	rec.Sent(id)
	list := func(one string, n int) string { return "[" + strings.Repeat(one+",", n-1) + one + "]" }
	rule := func(name string) string {
		return list(`{"rule":"`+name+`","at":"0","applied":true,"because":""}`, 2000)
	}
	answer := answerTo(id)
	for old, all := range map[string]string{
		`"v":[]`:    `"v":` + rule("v2"),
		`"y":[]`:    `"y":` + rule("y9"),
		`"kept":[]`: `"kept":` + list(`{"path":"p","because":"focus"}`, 5000),
		`"u":[{"rule":"u2","at":"0","applied":true,"because":""}]`:                `"u":` + rule("u2"),
		`"patch":[{"type":"characterData","target":"p","added":[],"removed":[]}]`: `"patch":` + list(`{"type":"characterData","target":"p","added":[],"removed":[]}`, 2000),
	} {
		if !strings.Contains(answer, old) {
			t.Fatalf("%s is not in the answer", old)
		}
		answer = strings.Replace(answer, old, all, 1)
	}
	rec.Answer("a", []byte(answer))
	if r := complete(t, done); r.Verdict.Value == nil || *r.Verdict.Value != VerdictCorrect {
		t.Errorf("the verdict is %+v: %s", r.Verdict, r.Note)
	}
}
