package inspect

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"unicode/utf16"
	"unicode/utf8"
)

// Log writes each complete record to w: as text for a person, or as one line of
// JSON for a program. A second call replaces the first one.
//
// The log has the keys of rows and the actions of the templates, and no other value
// of the app.
func (rec *Recorder) Log(w io.Writer, asJSON bool) {
	write := func(r Record) { _ = WriteText(w, rec.info.Catalogue.Stages, r, false) }
	if asJSON {
		write = func(r Record) {
			if b, err := json.Marshal(lineOf(r)); err == nil {
				_, _ = w.Write(append(printable(b), '\n'))
			}
		}
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	rec.log = write
}

// NewLog returns a Recorder that only writes a log to w. It keeps no record.
func NewLog(w io.Writer, asJSON bool) *Recorder {
	rec := NewRecorder(Info{}, nil)
	rec.keep = 0
	rec.Log(w, asJSON)
	return rec
}

// logLine is a record in the JSON log.
type logLine struct {
	Number      uint64    `json:"number"`
	Template    string    `json:"template"`
	Action      string    `json:"action"`
	Bytes       int       `json:"bytes"`
	Unchanged   int       `json:"unchanged"`
	Verdict     string    `json:"verdict"` // empty without one, and note says why
	Note        string    `json:"note,omitempty"`
	Differences []logDiff `json:"differences,omitempty"`
	WrongTree   *logSlot  `json:"wrongTree,omitempty"` // where the new tree is not the page of html/template
	Fault       *logFault `json:"fault,omitempty"`
	Earlier     uint64    `json:"earlier,omitempty"` // the first update of this page that the server sent wrong
	Slots       []logSlot `json:"slots"`
	Rules       []logRule `json:"rules"`
}

type logDiff struct {
	Path string `json:"path"`
	Kind string `json:"kind"`
}

type logFault struct {
	Stage   string `json:"stage"`
	Rule    string `json:"rule,omitempty"`
	Sent    string `json:"sent,omitempty"`
	NotSent string `json:"notSent,omitempty"`
}

type logSlot struct {
	At    string `json:"at"`
	Slot  string `json:"slot,omitempty"` // its action, with the file and the line
	Bytes int    `json:"bytes,omitempty"`
}

type logRule struct {
	ID      string `json:"id"`
	At      string `json:"at"`
	Slot    string `json:"slot,omitempty"`
	Applied bool   `json:"applied"`
	Stopped bool   `json:"stopped,omitempty"`
	Because string `json:"because,omitempty"`
}

func lineOf(r Record) logLine {
	l := logLine{Number: r.ID, Template: r.Template, Action: r.Title, Note: r.Note, Earlier: r.Earlier, Slots: []logSlot{}, Rules: []logRule{}}
	names := slotNames(r)
	if c := r.Stages["build"].Check.Value; c != nil && !c.OK {
		l.WrongTree = &logSlot{At: c.At, Slot: nameOf(names, c.At)}
	}
	if f := r.Fault.Value; f != nil {
		l.Fault = &logFault{f.Stage, f.Rule, f.Sent, f.NotSent}
	}
	if r.Verdict.Value != nil {
		l.Verdict = *r.Verdict.Value
	}
	if r.Unchanged.Value != nil {
		l.Unchanged = *r.Unchanged.Value
	}
	for _, d := range r.Differences {
		l.Differences = append(l.Differences, logDiff{d.Path, d.Kind})
	}
	if r.Sizes.Value != nil {
		at := map[string]int{}
		for _, s := range *r.Sizes.Value {
			l.Bytes += s.Bytes
			if s.At == "" {
				continue
			}
			if i, ok := at[s.At]; ok {
				l.Slots[i].Bytes += s.Bytes
				continue
			}
			at[s.At] = len(l.Slots)
			l.Slots = append(l.Slots, logSlot{s.At, nameOf(names, s.At), s.Bytes})
		}
	}
	for _, s := range Stages() {
		for _, list := range s.Lists {
			p := r.Stages[s.ID].Rules[list.ID]
			if p.Value == nil {
				continue
			}
			for _, d := range *p.Value {
				because := d.Because
				if s.ID != "diff" {
					because = "" // it can be the text of an error, or of a browser
				}
				l.Rules = append(l.Rules, logRule{d.Rule, d.At, nameOf(names, d.At), d.Applied, d.Stopped, because})
			}
		}
	}
	return l
}

// printable writes each character that a terminal does not print as \uXXXX.
func printable(line []byte) []byte {
	out := make([]byte, 0, len(line))
	for _, c := range string(line) {
		switch {
		case strconv.IsPrint(c):
			out = utf8.AppendRune(out, c)
		case c > 0xffff:
			a, b := utf16.EncodeRune(c)
			out = fmt.Appendf(out, `\u%04x\u%04x`, a, b)
		default:
			out = fmt.Appendf(out, `\u%04x`, c)
		}
	}
	return out
}
