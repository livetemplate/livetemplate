package livetemplate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"strings"
	"sync"

	"github.com/livetemplate/livetemplate/inspect"
	"github.com/livetemplate/livetemplate/internal/build"
	"github.com/livetemplate/livetemplate/internal/codeplace"
	"github.com/livetemplate/livetemplate/internal/diff"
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
// form, and the page has no authentication. Behind a proxy, the check of the
// host name does not help.
func WithInspect(rec *inspect.Recorder) Option {
	if rec != nil {
		rec.SetCompare(samePage)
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
	old       json.RawMessage // the server copy before the update
	built     json.RawMessage // the new tree, when the server copy is another one
	diff      diff.Recorder
}

// newTrace starts the record of an update that no message of the browser asked
// for. title is its name until asks gives it one.
func newTrace(rec *inspect.Recorder, transport, title string) *updateTrace {
	if rec == nil {
		return nil
	}
	tr := &updateTrace{rec: rec, transport: transport, r: inspect.Record{ID: rec.NextID(), Title: title, Stages: map[string]inspect.Stage{}}}
	tr.none("click", "up")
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

// on is the connection of the update.
func (tr *updateTrace) on(connection uint64) *updateTrace {
	if tr != nil {
		tr.r.Connection = connection
		tr.browser = socketName(connection)
	}
	return tr
}

// of is the template of the update.
func (tr *updateTrace) of(template string) {
	if tr != nil {
		tr.r.Template = template
	}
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

// number is the number that the message has, or 0 for no number.
func (tr *updateTrace) number() uint64 {
	if tr == nil {
		return 0
	}
	return tr.r.ID
}

func fromCore[T any](v T) inspect.Part[T] {
	return inspect.Part[T]{Source: inspect.SourceCore, Value: &v}
}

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
		s.Data = inspect.Part[json.RawMessage]{Source: inspect.SourceCore, None: true}
		tr.r.Stages[stage] = s
	}
}

func (tr *updateTrace) rules(stage, list string, ds []inspect.Decision) {
	s := tr.r.Stages[stage]
	if s.Rules == nil {
		s.Rules = map[string]inspect.Part[[]inspect.Decision]{}
	}
	if len(ds) == 0 {
		s.Rules[list] = inspect.Part[[]inspect.Decision]{Source: inspect.SourceCore, None: true}
	} else {
		s.Rules[list] = fromCore(ds)
	}
	tr.r.Stages[stage] = s
}

func decided(rule, at, because string, code codeplace.Place) inspect.Decision {
	return inspect.Decision{Rule: rule, At: at, Applied: true, Because: because, Code: location(code)}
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

// firstTree records that the full tree is sent, because there is no copy to
// compare with.
func (tr *updateTrace) firstTree(old *build.TreeNode) {
	if tr == nil {
		return
	}
	because := "The server has no copy yet."
	if old != nil {
		because = "The server has only the HTML of the page, because Build failed."
	}
	tr.rules("diff", "c", []inspect.Decision{decided("c0", "Page", because, codeplace.Caller(1))})
}

// keeps records rule p: what happens to the server copy.
func (tr *updateTrace) keeps(rule, because string) {
	if tr != nil {
		tr.rules("retain", "p", []inspect.Decision{decided(rule, "Page", because, codeplace.Caller(1))})
	}
}

// noChange keeps the new tree of an update in which Diff found no change. The
// server copy then stays, and shows no change that Diff missed.
func (tr *updateTrace) noChange(tree *build.TreeNode) {
	if tr != nil {
		tr.built = treeJSON(tree)
	}
}

// trees records Build, Diff and Retain. changes is what Diff found, and copy is
// the server copy from now on. kept is copy as JSON, because the next update
// takes the rows out of copy.
func (tr *updateTrace) trees(changes, kept json.RawMessage, copy *build.TreeNode) {
	if tr.built == nil {
		tr.built = kept
	}
	tr.data("build", inspect.BuildData{Tree: tr.built})
	tr.data("diff", inspect.DiffData{Old: tr.old, Changes: changes})
	if tr.r.Stages["diff"].Rules == nil {
		lists := map[string][]inspect.Decision{}
		for _, d := range tr.diff.Decisions {
			list := d.Rule.ID[:1]
			lists[list] = append(lists[list], inspect.Decision{
				Rule: d.Rule.ID, At: d.At, Applied: d.Applied, Stopped: d.Stopped, Because: d.Because, Code: location(d.Code),
			})
		}
		tr.rules("diff", "c", lists["c"])
		tr.rules("diff", "x", lists["x"])
		tr.rules("diff", "l", lists["l"])
		tr.rules("diff", "j", lists["j"])
		if n := tr.diff.LeftOut; n > 0 {
			tr.r.Note = fmt.Sprintf("The record leaves out %d decisions of Diff.", n)
		}
	} else {
		for _, list := range []string{"x", "l", "j"} {
			tr.rules("diff", list, nil)
		}
	}

	forms := map[string]string{}
	var q []inspect.Decision
	for _, l := range diff.KeptLists(copy) {
		forms[l.At] = "full rows"
		if l.Small {
			forms[l.At] = "keys and a hash of each row"
		}
		q = append(q, inspect.Decision{Rule: l.Rule, At: l.At, Applied: true, Because: l.Because, Code: keepCode})
	}
	tr.data("retain", inspect.RetainData{Tree: kept, Forms: forms})
	tr.rules("retain", "q", q)
}

// keepCode is the code of list q. The rule applies at the start of the next
// update, so the record of this one cannot ask the code where it is.
var keepCode = inspect.Location{File: "internal/diff/transition.go", Func: "keepRule"}

// page records the correct page, which is html/template's live part.
func (tr *updateTrace) page(html string) {
	if tr != nil {
		tr.r.Correct = fromCore(html)
	}
}

// failed records an update that gets no message. end then ends the record.
func (tr *updateTrace) failed(rule string, err error) {
	if tr == nil {
		return
	}
	tr.rules("retain", "p", []inspect.Decision{decided(rule, "Page", err.Error(), codeplace.Caller(1))})
	tr.none("encode", "down")
	tr.r.Sizes = inspect.Part[[]inspect.Size]{Source: inspect.SourceCore, None: true}
	tr.r.Unchanged = inspect.Part[int]{Source: inspect.SourceCore, None: true}
	tr.r.Number = inspect.Part[int]{Source: inspect.SourceCore, None: true}
	tr.r.Verdict = inspect.Part[string]{Source: inspect.SourceCore, None: true}
	tr.r.Note = "Core sent no message."
}

// end ends the record of an update without a message. A function of OnRecord can
// use the template, so the caller must not hold its lock.
func (tr *updateTrace) end() {
	if tr != nil {
		tr.rec.Start(tr.r, "")
		tr.rec.Complete(tr.r.ID)
	}
}

// send keeps the record, and then sends the message. In this sequence, an answer
// of the browser always finds the record.
func (tr *updateTrace) send(msg []byte, write func([]byte) error) error {
	if tr == nil {
		return write(msg)
	}
	tr.data("encode", inspect.MessageData{Bytes: len(msg), Message: string(msg)})
	sizes, unchanged := send.Sizes(msg, tr.old)
	tr.r.Sizes, tr.r.Unchanged = fromCore(sizes), fromCore(unchanged)
	if tr.transport != "" {
		tr.r.Number = fromCore(int(tr.r.ID))
	}
	tr.rec.Start(tr.r, tr.browser)
	if err := write(msg); err != nil {
		tr.rec.NoAnswer(tr.r.ID, "Core could not send the message.")
		return err
	}
	tr.rec.Change(tr.r.ID, func(r *inspect.Record) {
		next := &updateTrace{r: *r}
		next.r.Stages = maps.Clone(r.Stages)
		if tr.transport == "" {
			next.none("down")
		} else {
			next.data("down", inspect.WireData{Transport: tr.transport, Bytes: len(msg), Message: string(msg)})
		}
		*r = next.r
	})
	if tr.transport == "" {
		tr.rec.NoAnswer(tr.r.ID, "The app sends its updates itself, so no browser answers.")
	} else {
		tr.rec.Sent(tr.r.ID)
	}
	return nil
}

// answerPrefix is the start of the message in which a browser says what it did
// with an update.
var answerPrefix = []byte(`{"action":"__inspect__",`)

// answers takes a message of a browser that is an answer to an update. It is
// no action, so it comes before the rate limit.
func (h *liveHandler) answers(browser string, message []byte) bool {
	if h.inspect == nil || !bytes.HasPrefix(message, answerPrefix) {
		return false
	}
	h.inspect.Answer(browser, message)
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
