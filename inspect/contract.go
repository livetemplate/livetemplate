// Package inspect defines the record of one update, from the click to the
// changed page, and the lines that say which parts of it core records today.
package inspect

import (
	"encoding/json"
	"fmt"
)

// Version changes when the shape of Record or Catalogue changes.
const Version = 3

// The values of Part.Source.
const (
	SourceCore    = "core"
	SourceClient  = "client"
	SourceExample = "example"
)

// The values of Record.Verdict. An update is too large when more than half of
// its message did not change.
const (
	VerdictCorrect  = "correct"
	VerdictWrong    = "wrong"
	VerdictTooLarge = "too-large"
)

// Record is the data of one update. Each line of the table in Lines names one
// Part of it.
type Record struct {
	Version   int
	ID        uint64    // the key in the store, one count for the process
	Title     string    // the name of the update, such as "Add Ship it"
	Number    Part[int] // in the message, and sent back by the browser
	Slots     Part[[]Slot]
	Stages    map[string]Stage // by stage id
	Sizes     Part[[]Size]     // the parts of the message, in order
	Unchanged Part[int]        // bytes that did not change, and 0 is a value
	Before    Part[string]     // the page, from the browser
	After     Part[string]     // the page, from the browser
	Correct   Part[string]     // the page, from core
	Verdict   Part[string]
	Fault     Part[Cause] // the stage and rule that sent a wrong page
	Extra     Part[Cause] // the stage and rule that sent bytes that did not change

	// The fields below are not lines.
	Template    string       // the name of the template
	Connection  uint64       // one number for each connection, or 0 for HTTP
	Note        string       // why the record has no verdict
	Earlier     uint64       // the first update of this page that the server sent wrong, or 0
	Differences []Difference // at most three, when the page is wrong
	Kept        []Kept       // the places that the verdict does not compare
}

// Difference is one place where the page in the browser is not the correct
// page.
type Difference struct {
	Path      string // such as ul > li[data-key="1"]
	Kind      string // "text", "attribute", "missing", "extra" or "place"
	Got, Want string // a log does not print them
}

// Kept is a place that the client keeps on purpose, such as the field with
// the focus. An empty Attr means the element with all that is in it.
type Kept struct{ Path, Attr, Because string }

// Stage is what one stage did in an update. Data is a JSON object with these
// fields, by stage id. A tree, and the Changes of diff and decode, have the
// form of the message. A Message is a string, so that it keeps the exact bytes.
//
//	click   Action, Data
//	up      Transport, Bytes, Message
//	action  Before and After: the state, or its size if it has more than 64 KB. Reply:
//	        the "meta" of the message, if it answers an action
//	data    Names: the data that the template reads, by name. A method that did not
//	        run is not there. A value that JSON does not have is its type, and a value
//	        of more than 64 KB is its size
//	build   Tree
//	diff    Old: the server copy. Changes
//	encode  Bytes, Message
//	retain  Tree. Forms: how the copy keeps each list, by the path of its slot:
//	        "full rows" or "keys and hashes"
//	down    Transport, Bytes, Message
//	decode  Changes
//	merge   Before and After: the browser copy
//	render  HTML
//	patch   Changes: a list of {type, target, attr, added, removed}
type Stage struct {
	Data  Part[json.RawMessage]
	Rules map[string]Part[[]Decision] // by rule list id
	Check Part[Check]
}

// ClickData is the Data of the stage click.
type ClickData struct {
	Action string
	Data   any
}

// ActionData is the Data of the stage action.
type ActionData struct {
	Before, After json.RawMessage
	Reply         json.RawMessage `json:",omitempty"`
}

// WireData is the Data of the stages up and down.
type WireData struct {
	Transport string
	Bytes     int
	Message   string
}

// NamesData is the Data of the stage data. The name "." is the full state.
type NamesData struct{ Names map[string]json.RawMessage }

// BuildData is the Data of the stage build.
type BuildData struct{ Tree json.RawMessage }

// DiffData is the Data of the stage diff.
type DiffData struct{ Old, Changes json.RawMessage }

// RenderData is the Data of the stage render.
type RenderData struct{ HTML string }

// RetainData is the Data of the stage retain.
type RetainData struct {
	Tree  json.RawMessage
	Forms map[string]string
}

// MessageData is the Data of the stage encode.
type MessageData struct {
	Bytes   int
	Message string
}

// Part is a value with its source. An empty Source means that nothing
// recorded it.
type Part[T any] struct {
	Source string
	None   bool // does not apply, such as the click of the first update
	Value  *T
}

// Decision is what one rule said. Because is not empty when Applied is false.
// It has the keys of rows and counts, and never the value of a slot, because a
// log shows it.
//
// At is "Page" for the whole page, or the path of a slot: the numbers of the
// slots from the top, and the key of a row as a JSON string in brackets. For
// example, 2["3"].1 is slot 1 of the row "3" of the list in slot 2. A rule
// about a click names the element, such as "form". For a rule of Compile it is
// "Page", and Place is the line in the template, if the rule has one.
type Decision struct {
	Rule, At string
	Place    Place `json:",omitzero"`
	Applied  bool
	Stopped  bool // the rule did not apply, and the change was necessary
	Because  string
	Code     Location
}

// Check compares the result of a stage with a value that the stage did not
// make. The check of build has the HTML from the first difference on, and At is the
// slot there, or "Page" before the first slot. The checks of diff and encode have the
// first value that is not equal, and At is its path, as in a Decision.
type Check struct {
	OK        bool
	At        string          // the ID or the path of a slot, or empty
	Kind      string          `json:",omitempty"` // what Got and Want are: "value", "html", "rows", "key", "form", "op", "title", "tags", "message", or empty
	Got, Want json.RawMessage // Want is null if nothing fits
	Follows   string          // the id of an earlier stage whose check failed
}

type Cause struct {
	Stage, Rule, Because string
	Sent, NotSent        string // a fault: what the stage sent, and what it did not send
	Code                 Location
}

// Size is one part of a message. At is the path of a slot, and Label is then
// "changes" or "did not change". Without At, Label is "page HTML", "table of
// static HTML", "title", "the reply", "the update number" or "the rest", which
// is the names and brackets of the message, the number of its format, the number
// of the action that it answers, and the names of its reset.
type Size struct {
	At, Label string
	Bytes     int
}

// Slot is a slot of the new tree. Two slots can have one ID: the rows of a list
// can show different parts of the template.
type Slot struct {
	ID     string  // its path, with [] in place of the key of a row: 2[].1
	Source string  // the action as in the file, without its body: {{range .Todos}}
	Place  Place   // the action
	Calls  []Place // the {{template}} calls around it, outermost first
}

// Place is a line of a template file. File is the Name of a File.
type Place struct {
	File string
	Line int
}

// String returns the place as in an error of Go: page.tmpl:12.
func (p Place) String() string { return fmt.Sprintf("%s:%d", p.File, p.Line) }

// Template is what Compile did with the files of a template. It happens one time,
// before the first update.
type Template struct {
	Name  string
	Files []File
	Rules map[string][]Decision // by rule list id. Place is the file or the call that the rule is about
}

// File is a template file as the developer wrote it.
type File struct{ Name, Text string }

// Location is a function. A decision of core also has the line of the code that
// decided. URL is only in a saved set, and points to a release tag.
type Location struct {
	File, Func, URL string
	Line            int
}

// Catalogue describes the stages and their rules. It does not change from
// update to update.
type Catalogue struct {
	Compile StageInfo   // it runs one time for each template, before the updates
	Stages  []StageInfo // in the order of an update
}

// Saved is a set of records from an earlier version, with the rules of that
// version. A rule can say something else today.
type Saved struct {
	Catalogue Catalogue
	Templates []Template
	Records   []Record
}

// Updates is what GET /updates gives. The page asks for it again and again,
// so it has the two things that can change while the page is open.
type Updates struct {
	Start  string    // differs for each Recorder, so the page sees a restart
	Status string    // such as "behind: <commit>", or empty
	List   []Summary // oldest first
}

type Summary struct {
	ID    uint64
	Title string
}

// Contract is what GET /contract gives.
type Contract struct {
	Version int
	Lines   []Line
	Saved   []string // the names for GET /saved/{name}
	Release string   // the release tag of core, for links to its code, or empty
	Info
}

// Info is what the app knows about itself.
type Info struct {
	Catalogue                Catalogue
	CoreCommit, ClientCommit string

	// Hosts are the host names, without a port, that can serve the page. An
	// IP address and localhost always can.
	Hosts []string `json:"-"`
}

type StageInfo struct {
	ID, Name  string
	Side      string     // "browser", "connection" or "server"
	Work      string     // what the stage does
	Promise   string     // what the stage must give
	Keeps     string     // the side whose copy the stage changes, or empty
	Code      []Location // more than one when two functions do the same work
	Check     *CheckInfo
	CheckNote string // why the stage has no check
	Lists     []RuleList
}

// CheckInfo says what the check of a stage compares, and with what.
type CheckInfo struct{ Compares, With string }

type RuleList struct {
	ID, Title string
	Mode      string // "first": one rule applies. "all": each rule can apply.
	Rules     []Rule
}

type Rule struct {
	ID, When, Then string
	Code           Location
}
