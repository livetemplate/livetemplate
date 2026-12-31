package livetemplate

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/livetemplate/livetemplate/inspect"
	"github.com/livetemplate/livetemplate/internal/codeplace"
	"github.com/livetemplate/livetemplate/internal/context"
	"github.com/livetemplate/livetemplate/internal/diff"
	"github.com/livetemplate/livetemplate/internal/parse"
	"github.com/livetemplate/livetemplate/internal/send"
)

// WithInspect records each update in rec, which also serves the page that shows
// the records. Each message to the browser then has its number. Serve the page on
// an address that only you can reach, for example on its own port:
//
//	rec := inspect.NewRecorder(inspect.Info{}, nil)
//	tmpl := livetemplate.Must(livetemplate.New("app", livetemplate.WithInspect(rec)))
//	http.Handle("/", tmpl.Handle(ctrl, livetemplate.AsState(state)))
//	go func() { log.Fatal(http.ListenAndServe("127.0.0.1:8091", rec)) }()
//
// Then open http://localhost:8091/. If you use another host name, put it in
// Info.Hosts.
//
// It is for development. Each browser sends its page back after each update, so
// that rec can compare it with the correct page, and the updates are slower.
// The records hold what your users send and see, also what they type into a
// form. They hold the full state before and after each action, also the fields that
// the template does not show, and the template files. The page has no authentication.
// Behind a proxy, the check of the host name does not help.
func WithInspect(rec *inspect.Recorder) Option {
	if rec != nil {
		rec.SetCompare(samePage)
		rec.SetCompareTrees(sameTree)
	}
	return func(c *Config) {
		c.Inspect = rec
	}
}

// startInspectLog turns the log of LVT_INSPECT on, for an app that knows nothing
// about it. A recorder of the app writes the log too. All other templates of the
// process share one, which keeps no record.
func (c *Config) startInspectLog() {
	if c.inspectLog == "" {
		return
	}
	warnInspectLog.Do(func() {
		slog.Warn("LVT_INSPECT is on: each browser sends its page back to this server, and the updates are slower. Do not use it in an app with real users.",
			slog.String("component", "inspect"))
	})
	switch asJSON := c.inspectLog == "json"; {
	case c.Inspect != nil:
		c.Inspect.Log(toStderr{}, asJSON)
	case asJSON:
		WithInspect(sharedJSONLog())(c)
	default:
		WithInspect(sharedTextLog())(c)
	}
}

var (
	warnInspectLog sync.Once
	sharedTextLog  = sync.OnceValue(func() *inspect.Recorder { return inspect.NewLog(toStderr{}, false) })
	sharedJSONLog  = sync.OnceValue(func() *inspect.Recorder { return inspect.NewLog(toStderr{}, true) })
)

type toStderr struct{}

func (toStderr) Write(b []byte) (int, error) { return os.Stderr.Write(b) }

// updateTrace makes the record of one update. The code that starts the update
// makes the trace, and gives it to each stage as an argument. A nil trace
// records nothing, so without WithInspect a stage pays only for a nil check.
type updateTrace struct {
	rec       *inspect.Recorder
	transport string // "websocket", "http", or "" for an app that sends the update itself
	browser   string // the connection or the session that can answer
	r         inspect.Record
	old       json.RawMessage     // the server copy before the update
	action    *inspect.ActionData // of a turn that runs a method
	diff      diff.Recorder
	checked   checked
	message   []byte // the message of the update, or nil after an error
	noAnswer  string // why no browser answers, or empty
	noMessage bool   // the update ended with an error
	handler   inspect.Handler
	method    string // the action of a client whose method ran, or empty
	html      string // the page after the update
	// actionAttrs is that of the template.
	actionAttrs *regexp.Regexp
}

// newTrace starts the record of an update that no message of the browser asked
// for. title is its name until asks gives it one.
func newTrace(t *Template, transport, title string) *updateTrace {
	rec := t.config.Inspect
	if rec == nil {
		return nil
	}
	tr := &updateTrace{rec: rec, transport: transport, actionAttrs: t.actionAttrs, r: inspect.Record{
		ID: rec.NextID(), Title: title, Template: t.name, Stages: map[string]inspect.Stage{},
	}}
	tr.none("click", "up", "action")
	tr.rules("action", "m", nil)
	tr.rules("action", "r", nil)
	tr.rules("down", "t", nil)
	return tr
}

// asks records the message that the update answers. The action gets the parsed
// data and can change it, so call this before the action runs. raw is nil for a
// message with files.
func (tr *updateTrace) asks(msg message, raw []byte, size int) *updateTrace {
	if tr == nil {
		return nil
	}
	tr.r.Title = msg.Action
	tr.data("click", inspect.ClickData{Action: msg.Action, Data: msg.Data})
	tr.data("up", inspect.WireData{Transport: tr.transport, Bytes: size, Message: string(raw)})
	return tr
}

// kind records rule m: what the message of the browser is.
func (tr *updateTrace) kind(rule string) {
	if tr != nil && rule != "" {
		tr.rules("action", "m", []inspect.Decision{decided(rule, "", codeplace.Caller(1))})
	}
}

// before and after record the data of the app around its method. The method can change a
// map in place, so before makes its JSON at once.
func (tr *updateTrace) before(state any) {
	if tr != nil {
		tr.action = &inspect.ActionData{Before: valueJSON(state)}
	}
}

func (tr *updateTrace) after(state any) {
	if tr != nil {
		tr.action.After = valueJSON(state)
		tr.data("action", tr.action)
	}
}

// result records rule r: which data the page has after the method. A log shows because, so
// it never has the text of an error.
func (tr *updateTrace) result(rule, because string) {
	if tr != nil {
		tr.rules("action", "r", []inspect.Decision{decided(rule, because, codeplace.Caller(1))})
	}
}

// replies adds the reply in a message to the data of the action.
func (tr *updateTrace) replies(msg []byte) {
	if tr.action == nil {
		return
	}
	var m struct {
		Meta json.RawMessage `json:"meta"`
	}
	if json.Unmarshal(msg, &m) == nil {
		tr.action.Reply = m.Meta
		tr.data("action", tr.action)
	}
}

// went records rule t: how the message went to the browser. rule is empty if the app sends
// its updates itself.
func (tr *updateTrace) went(rule string, err error) {
	if rule == "" {
		return
	}
	because, code := "", codeplace.Place{File: "internal/session/registry.go", Func: "Connection.queue"}
	switch rule {
	case "t1":
		code = codeplace.Place{File: "http_page.go", Func: "writeUpdate"}
	case "t3":
		because = "The WebSocket is open and the queue has space."
	case "t4":
		because = "The queue was full, and then it had space."
		if err != nil {
			because = "The queue was full, and it got no space."
		}
	}
	tr.rules("down", "t", []inspect.Decision{decided(rule, because, code)})
}

// on is the connection of the update.
func (tr *updateTrace) on(connection uint64) *updateTrace {
	if tr != nil {
		tr.r.Connection = connection
		tr.browser = socketName(connection)
	}
	return tr
}

// socketName and sessionName name the browser that got an update, so that no
// other one can answer it.
func socketName(connection uint64) string { return fmt.Sprintf("websocket %d", connection) }

func sessionName(groupID, path string) string { return "http " + groupID + " " + path }

// onSession is the session and the path of an update over HTTP.
func (tr *updateTrace) onSession(groupID, path string) *updateTrace {
	if tr != nil {
		tr.browser = sessionName(groupID, path)
	}
	return tr
}

// number is the number that the message has. It is 0 without WithInspect, and
// when an app sends the message itself, because no browser answers core then.
func (tr *updateTrace) number() uint64 {
	if tr == nil || tr.transport == "" {
		return 0
	}
	return tr.r.ID
}

func fromCore[T any](v T) inspect.Part[T] {
	return inspect.Part[T]{Source: inspect.SourceCore, Value: &v}
}

// noPart is a part that does not apply to the update.
func noPart[T any]() inspect.Part[T] { return inspect.Part[T]{Source: inspect.SourceCore, None: true} }

// data sets the data of a stage. A value that JSON does not have leaves the
// stage without data.
func (tr *updateTrace) data(stage string, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	s := tr.r.Stages[stage]
	s.Data = fromCore(json.RawMessage(b))
	tr.r.Stages[stage] = s
}

// none says that a stage has no data in this update.
func (tr *updateTrace) none(stages ...string) {
	for _, stage := range stages {
		s := tr.r.Stages[stage]
		s.Data = noPart[json.RawMessage]()
		tr.r.Stages[stage] = s
	}
}

func (tr *updateTrace) rules(stage, list string, ds []inspect.Decision) {
	s := tr.r.Stages[stage]
	if s.Rules == nil {
		s.Rules = map[string]inspect.Part[[]inspect.Decision]{}
	}
	if len(ds) == 0 {
		s.Rules[list] = noPart[[]inspect.Decision]()
	} else {
		s.Rules[list] = fromCore(ds)
	}
	tr.r.Stages[stage] = s
}

func decided(rule, because string, code codeplace.Place) inspect.Decision {
	return inspect.Decision{Rule: rule, At: "Page", Applied: true, Because: because, Code: location(code)}
}

func location(p codeplace.Place) inspect.Location {
	return inspect.Location{File: p.File, Func: p.Func, Line: p.Line}
}

// recorder is what Diff gives its decisions to.
func (tr *updateTrace) recorder() *diff.Recorder {
	if tr == nil {
		return nil
	}
	return &tr.diff
}

// keeps records rule p: what happens to the server copy.
func (tr *updateTrace) keeps(rule string) {
	if tr != nil {
		tr.rules("retain", "p", []inspect.Decision{decided(rule, "", codeplace.Caller(1))})
	}
}

// reads records Data: what the template reads from the state of the app. It calls
// no method of the state.
func (tr *updateTrace) reads(data *context.Data, names []string) {
	read := inspect.NamesData{Names: map[string]json.RawMessage{}}
	for _, name := range names {
		if v, ok := data.Read(name); ok {
			read.Names[name] = valueJSON(v)
		}
	}
	tr.data("data", read)
	rule, because := data.Rule()
	tr.rules("data", "d", []inspect.Decision{decided(rule, because, codeplace.Place{File: "internal/context/data.go", Func: "NewData"})})
}

// maxValue is how much of one value of the app a record holds.
const maxValue = 64 << 10

// valueJSON returns a value of the app as JSON, or its type if JSON does not have
// it. A method of the value that makes its JSON can panic, and the update must go on.
func valueJSON(v any) (out json.RawMessage) {
	defer func() {
		if recover() != nil || out == nil {
			out, _ = json.Marshal(fmt.Sprintf("a value of the type %T", v))
		}
	}()
	out, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	if len(out) > maxValue {
		out, _ = json.Marshal(fmt.Sprintf("a value of %d bytes", len(out)))
	}
	return out
}

// slots records the slots of the new tree, and the check of Build.
func (tr *updateTrace) slots(built parse.Output) {
	slots := make([]inspect.Slot, len(built.Slots))
	for i, s := range built.Slots {
		slots[i] = inspect.Slot{ID: s.ID, Source: s.Source, Place: inspect.Place(s.Place)}
		for _, c := range s.Calls {
			if call := inspect.Place(c); call != slots[i].Place { // a {{block}} is on one line
				slots[i].Calls = append(slots[i].Calls, call)
			}
		}
	}
	tr.r.Slots = fromCore(slots)

	c := inspect.Check{OK: true}
	if d := built.Check(); d != nil {
		c.OK, c.At = false, cmp.Or(d.Slot, "Page")
		c.Got, _ = json.Marshal(d.Got)
		c.Want, _ = json.Marshal(d.Want)
	}
	s := tr.r.Stages["build"]
	s.Check = fromCore(c)
	tr.r.Stages["build"] = s
}

// shorten gives each file on the disk a name for a record: its path from the folder
// of the program, or else from the folder that has all such files.
func shorten(sources []parse.Source) {
	here, _ := os.Getwd()
	common := ""
	inside := func(dir, file string) (string, bool) {
		in, err := filepath.Rel(dir, file)
		return in, err == nil && filepath.IsLocal(in)
	}
	var far []int
	for i, s := range sources {
		if !filepath.IsAbs(s.Name) {
			continue
		}
		if in, ok := inside(here, s.Name); ok {
			sources[i].Shown = in
			continue
		}
		far = append(far, i)
		common = cmp.Or(common, filepath.Dir(s.Name))
		for _, ok := inside(common, s.Name); !ok && common != filepath.Dir(common); _, ok = inside(common, s.Name) {
			common = filepath.Dir(common)
		}
	}
	for _, i := range far {
		sources[i].Shown, _ = inside(common, sources[i].Name)
	}
}

// recordCompile gives the recorder the files of a template, and the rules that
// Compile used for them.
func (t *Template) recordCompile(sources []parse.Source, rules []parse.Decision) {
	info := inspect.Template{Name: t.name, Rules: map[string][]inspect.Decision{}}
	for _, s := range sources {
		info.Files = append(info.Files, inspect.File{Name: cmp.Or(s.Shown, s.Name), Text: s.Text})
	}
	for _, d := range rules {
		x := decided(d.Rule, d.Because, d.Code)
		x.Place = inspect.Place(d.At)
		list := d.Rule[:1]
		info.Rules[list] = append(info.Rules[list], x)
	}
	t.config.Inspect.SetTemplate(info)
}

// trees records Build, Diff and Retain. next is the server copy from now on, and
// full is next with all its rows, because a copy does not keep all of them.
func (tr *updateTrace) trees(built parse.Output, changes, next, full *treeNode) {
	tree := treeJSON(built.Tree)
	kept := tree
	if full != tr.checked.new {
		kept = treeJSON(full)
	}
	if tr.checked.old != nil {
		tr.old = treeJSON(tr.checked.old)
	}
	tr.r.Correct, tr.html = fromCore(built.HTML), built.HTML
	// The new tree and not the copy, so that the record shows a change that Diff missed.
	tr.data("build", inspect.BuildData{Tree: tree})
	tr.slots(built)
	tr.lists(built)
	tr.data("diff", inspect.DiffData{Old: tr.old, Changes: treeJSON(changes)})
	lists := map[string][]inspect.Decision{}
	for _, d := range tr.diff.Decisions {
		list := d.Rule.ID[:1]
		lists[list] = append(lists[list], inspect.Decision{
			Rule: d.Rule.ID, At: d.At, Applied: d.Applied, Stopped: d.Stopped, Because: d.Because, Code: location(d.Code),
		})
	}
	for _, list := range []string{"c", "x", "l", "j"} {
		tr.rules("diff", list, lists[list])
	}
	if n := tr.diff.LeftOut; n > 0 {
		tr.r.Note = strings.TrimSpace(tr.r.Note + fmt.Sprintf(" The record leaves out %d decisions of Diff.", n))
	}

	forms := map[string]string{}
	var q []inspect.Decision
	for _, l := range diff.KeptLists(next) {
		forms[l.At] = "full rows"
		if l.Small {
			forms[l.At] = "keys and hashes"
		}
		q = append(q, inspect.Decision{Rule: l.Rule, At: l.At, Applied: true, Because: l.Because, Code: keepCode})
	}
	tr.data("retain", inspect.RetainData{Tree: kept, Forms: forms})
	tr.rules("retain", "q", q)
}

func treeJSON(tree *treeNode) json.RawMessage {
	b, err := tree.MarshalJSON()
	if err != nil {
		return nil
	}
	return b
}

// keepCode is the code of list q. The record is made before the rows leave the
// copy, so it cannot ask the code where it is.
var keepCode = inspect.Location{File: "internal/diff/transition.go", Func: "keepRule"}

// failed records an update that gets no message, and returns its error.
func (tr *updateTrace) failed(err error) error {
	if tr == nil {
		return err
	}
	tr.noMessage = true
	tr.rules("retain", "p", []inspect.Decision{decided("p0", err.Error(), codeplace.Caller(1))})
	tr.none("encode", "down")
	tr.noChecks()
	tr.r.Sizes = noPart[[]inspect.Size]()
	tr.r.Unchanged = noPart[int]()
	tr.r.Number = noPart[int]()
	tr.r.Verdict = noPart[string]()
	tr.r.Note = "Core sent no message."
	return err
}

// refuses records the message that the browser gets in place of an update. rule says how it
// went out, and err if core could send it.
func (tr *updateTrace) refuses(msg []byte, rule string, err error) {
	if tr == nil {
		return
	}
	tr.replies(msg)
	tr.went(rule, err)
	tr.data("encode", inspect.MessageData{Bytes: len(msg), Message: string(msg)})
	sizes, _, _ := send.Sizes(msg, tr.old)
	tr.r.Sizes = fromCore(sizes)
	if err != nil {
		tr.r.Note = notSentNote
		return
	}
	tr.data("down", inspect.WireData{Transport: tr.transport, Bytes: len(msg), Message: string(msg)})
	tr.r.Note = "Core refused the action, and the page did not change."
}

// saysError records the message for an error of the template. It has no tree. rule says how
// it went out, and err if core could send it.
func (tr *updateTrace) saysError(msg []byte, rule string, err error) {
	if tr == nil {
		return
	}
	tr.went(rule, err)
	tr.data("encode", inspect.MessageData{Bytes: len(msg), Message: string(msg)})
	if err != nil {
		tr.r.Note = notSentNote
		return
	}
	tr.data("down", inspect.WireData{Transport: tr.transport, Bytes: len(msg), Message: string(msg)})
	tr.r.Note = "The template has an error. Core told the browser, and the page did not change."
}

// opens records the address that the browser gets in place of an update.
func (tr *updateTrace) opens(msg []byte, transport string, err error) {
	if tr == nil {
		return
	}
	tr.result("r4", "")
	tr.noMessage = true
	tr.noChecks()
	tr.r.Sizes, tr.r.Unchanged = noPart[[]inspect.Size](), noPart[int]()
	tr.r.Number, tr.r.Verdict = noPart[int](), noPart[string]()
	tr.data("encode", inspect.MessageData{Bytes: len(msg), Message: string(msg)})
	if err != nil {
		tr.r.Note = notSentNote
		return
	}
	tr.data("down", inspect.WireData{Transport: transport, Bytes: len(msg), Message: string(msg)})
	tr.r.Note = "The method opens a different page, so core sent an address and no update."
}

const notSentNote = "Core could not send the message."

// send keeps the record, and then sends the message. In this sequence, an answer
// of the browser always finds the record. write also returns the rule of list t.
func (tr *updateTrace) send(msg []byte, write func([]byte) (rule string, err error)) error {
	if tr == nil {
		_, err := write(msg)
		return err
	}
	tr.message = msg
	tr.replies(msg)
	tr.data("encode", inspect.MessageData{Bytes: len(msg), Message: string(msg)})
	sizes, unchanged, same := send.Sizes(msg, tr.old)
	tr.r.Sizes, tr.r.Unchanged = fromCore(sizes), fromCore(unchanged)
	tr.extra(same)
	if tr.transport != "" {
		tr.r.Number = fromCore(int(tr.r.ID))
	}
	tr.rec.Start(tr.r, tr.browser)
	rule, err := write(msg)
	switch {
	case err != nil:
		tr.noAnswer = notSentNote
	case tr.transport == "":
		tr.noAnswer = "The app sends its updates itself, so no browser answers."
	}
	tr.rec.Change(tr.r.ID, func(r *inspect.Record) {
		next := &updateTrace{r: *r}
		next.r.Stages = maps.Clone(r.Stages)
		down := next.r.Stages["down"]
		down.Rules = maps.Clone(down.Rules)
		next.r.Stages["down"] = down
		next.went(rule, err)
		switch {
		case err != nil:
		case tr.transport == "":
			next.none("down")
		default:
			next.data("down", inspect.WireData{Transport: tr.transport, Bytes: len(msg), Message: string(msg)})
		}
		*r = next.r
	})
	return err
}

// finish checks the update and ends its record. The one who started the trace calls
// it after the write and without a lock of the page. The browser then has its message,
// and only the next update of the same connection waits for the checks.
func (tr *updateTrace) finish() {
	if tr != nil && tr.checked.ended != nil {
		defer close(tr.checked.ended)
	}
	if tr != nil {
		tr.app()
	}
	switch {
	case tr == nil:
	case tr.noMessage:
		tr.rec.Start(tr.r, "")
		tr.rec.Complete(tr.r.ID)
	case tr.message != nil:
		tr.checks()
		if tr.noAnswer != "" {
			tr.rec.NoAnswer(tr.r.ID, tr.noAnswer)
		} else {
			tr.rec.Sent(tr.r.ID)
		}
	}
}

// finishLater is finish for a request over HTTP. The browser has its reply only when
// the request ends, so the checks do not run in it. They wait for those of the update
// before it, because a wrong update changes what the next record says.
func (tr *updateTrace) finishLater() {
	if tr == nil {
		return
	}
	go func() {
		if before := tr.checked.before; before != nil {
			<-before
		}
		tr.finish()
	}()
}

// answerPrefix is the start of the message in which a browser says what it did
// with an update.
var answerPrefix = []byte(`{"action":"__inspect__",`)

// answers takes a message of a browser that is an answer to an update. It is
// no action, so it comes before the rate limit.
func (h *liveHandler) answers(browser string, message []byte) bool {
	rec := h.config.Template.config.Inspect
	if rec == nil || !bytes.HasPrefix(message, answerPrefix) {
		return false
	}
	rec.Answer(browser, message)
	return true
}

// parseAndCopyAction is parseActionFromHTTP, and gives also the text of the
// message. A message with files has no text here. The body of a form stays as it
// is, because net/http looks for the limit that the app put on it.
func parseAndCopyAction(r *http.Request) (message, []byte, error) {
	ct := r.Header.Get("Content-Type")
	form := strings.HasPrefix(ct, "application/x-www-form-urlencoded")
	var body bytes.Buffer
	if !form && r.Body != nil && !strings.HasPrefix(ct, "multipart/form-data") {
		r.Body = struct {
			io.Reader
			io.Closer
		}{io.TeeReader(r.Body, &body), r.Body}
	}
	msg, err := parseActionFromHTTP(r)
	if form {
		return msg, []byte(r.PostForm.Encode()), err
	}
	return msg, body.Bytes(), err
}
