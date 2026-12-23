package diff

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/livetemplate/livetemplate/internal/build"
	"github.com/livetemplate/livetemplate/internal/codeplace"
	"github.com/livetemplate/livetemplate/internal/keys"
)

// Limits of a record. A wide table compares thousands of slots in one update.
const (
	maxDecisions = 2000 // see kept
	maxNames     = 5    // the rows that a reason names
	maxName      = 60   // the length of a key in a reason
)

// Decision is what one rule said at one place. Because has keys and counts, and
// never the value of a slot.
type Decision struct {
	Rule    *Rule
	At      string // the path of a slot, such as 2["a"].1
	Applied bool
	Stopped bool // the rule did not apply, and the change was necessary
	Because string
	Code    codeplace.Place
}

// Recorder keeps the decisions of one comparison. A nil Recorder keeps
// nothing, so a rule calls it without a check. It makes each reason from the
// two values and not from the rule, because a wrong rule has a wrong reason.
type Recorder struct {
	Decisions []Decision
	LeftOut   int // the decisions over the limit
	path      []string
}

func (r *Recorder) enterSlot(i int) {
	if r == nil {
		return
	}
	step := strconv.Itoa(i)
	if len(r.path) > 0 {
		step = "." + step
	}
	r.path = append(r.path, step)
}

func (r *Recorder) enterRow(key string) {
	if r != nil {
		r.path = append(r.path, "["+quote(key)+"]")
	}
}

func (r *Recorder) leave() {
	if r != nil {
		r.path = r.path[:len(r.path)-1]
	}
}

// noCopy records the first tree of a page.
func (r *Recorder) noCopy() {
	if r == nil {
		return
	}
	r.path = append(r.path, "Page")
	r.add(NoCopy, true, false, "The server has no copy yet.")
	r.leave()
}

// slot records another rule of list c.
func (r *Recorder) slot(rule *Rule, oldValue, newValue interface{}) {
	if r == nil {
		return
	}
	why := ""
	oldNode, _ := oldValue.(*TreeNode)
	newNode, _ := newValue.(*TreeNode)
	switch rule {
	case SlotHTML:
		switch {
		case oldNode.Range != nil:
			why = "The old value was a list, and the new value is not."
		case newNode.Range != nil:
			why = "The new value is a list, and the old value was not."
		}
	case SlotValue:
		why = "The value changed."
		if oldNode != nil {
			why = "A part of the page became a text."
		}
	}
	r.add(rule, true, false, why)
}

// mark is a place in the decisions, to go back to.
type mark struct{ decisions, leftOut int }

func (r *Recorder) mark() mark {
	if r == nil {
		return mark{}
	}
	return mark{len(r.Decisions), r.LeftOut}
}

// fullList records why the client gets the full list. before is the mark before
// the rules of the list. The decisions about its rows go, because their changes
// are not sent.
func (r *Recorder) fullList(rule *Rule, oldNode, newNode *TreeNode, before mark) {
	if r == nil {
		return
	}
	why := ""
	switch rule {
	case FullRowHTML:
		why = "The key is in another slot of the rows."
		if !slices.Equal(oldNode.Range.Statics, newNode.Range.Statics) {
			why = "The static HTML of the rows changed."
		}
	case FullKeys:
		l := newList(oldNode.Range, newNode.Range)
		why = "Two rows of the new list have the key " + quote(repeated(l.newKeys)) + "."
		if len(l.newAt) == len(l.newKeys) {
			why = "Two rows of the old list have the key " + quote(repeated(l.oldKeys)) + "."
		}
	case FullPlaces:
		why = "New rows are in " + strconv.Itoa(newList(oldNode.Range, newNode.Range).insertPlaces()) + " places."
	case FullInRow:
		for _, d := range r.Decisions[before.decisions:] {
			if d.Rule.ID[0] == 'x' && d.Rule != ListsChanges {
				why = "The list at " + d.At + " must go in full: " + strings.TrimSuffix(lower(d.Because), ".") + "."
			}
		}
	}
	r.Decisions, r.LeftOut = r.Decisions[:before.decisions], before.leftOut
	r.add(rule, true, false, why)
}

// changes records that a list is sent as changes, and in which form the server
// has the old rows.
func (r *Recorder) changes(rule *Rule) {
	if r == nil {
		return
	}
	why := ""
	if rule == RowHash {
		why = "The server has only a hash of each row."
	}
	r.add(rule, true, false, why)
}

// rows records a rule of list l. It finds itself which rows are gone, new or
// changed, so a wrong rule does not hide the row that shows the bug.
func (r *Recorder) rows(rule *Rule, l *list, applied bool) {
	if r == nil {
		return
	}
	var gone, added, keptOld, keptNew []string
	for _, k := range l.oldKeys {
		if _, stays := l.newAt[k]; stays {
			keptOld = append(keptOld, k)
		} else {
			gone = append(gone, k)
		}
	}
	for _, k := range l.newKeys {
		if l.isOld(k) {
			keptNew = append(keptNew, k)
		} else {
			added = append(added, k)
		}
	}
	necessary, why := false, ""
	switch rule {
	case RowsGone:
		necessary, why = len(gone) > 0, "Each row of the old list is in the new list."
		if necessary {
			why = names(gone, "is", "are") + " not in the new list."
		}
	case RowsNew:
		necessary, why = len(added) > 0, "No row is new."
		if necessary {
			why = names(added, "is", "are") + " not in the old list."
		}
	case RowsChanged:
		var changed []string
		for _, k := range keptNew {
			if l.changed(k) {
				changed = append(changed, k)
			}
		}
		necessary, why = len(changed) > 0, "No row that stays has a changed value."
		if necessary {
			why = "A value in " + lower(names(changed, "changed", "changed")) + "."
		}
	case RowsOrder:
		necessary, why = !slices.Equal(keptOld, keptNew), "The rows that stay have the same order."
		if necessary {
			why = names(keptNew, "stays", "stay") + ". Their new order is " + some(keptNew) + "."
			if !applied && len(gone) > 0 {
				why += " " + names(gone, "is", "are") + " only in the old list."
			}
			if !applied && len(added) > 0 {
				why += " " + names(added, "is", "are") + " only in the new list."
			}
		}
	}
	r.add(rule, applied, necessary && !applied, why)
}

// changed compares a row of the new list with the old one, in the form that
// the server has.
func (l *list) changed(key string) bool {
	oldAt, row := l.oldAt[key], l.new.Items[l.newAt[key]].(*TreeNode)
	if s := l.old.StreamState; s != nil {
		return keys.ItemHashUint64(row.Dynamics) != s.Hashes[oldAt] || build.CalculateStaticsFingerprint(row) != s.Fingerprint
	}
	return !TreeNodeEqual(l.old.Items[oldAt].(*TreeNode), row)
}

// kept says that a decision has a place also over the limit. These are the ones
// that explain a wrong page: a stopped rule, the reason for a full list, and the
// rules of a list that is not in a row.
func (r *Recorder) kept(rule *Rule, stopped bool) bool {
	inRow := slices.ContainsFunc(r.path, func(step string) bool { return step[0] == '[' })
	switch rule.ID[0] {
	case 'c':
		return stopped
	case 'x':
		return !inRow || rule != ListsChanges
	}
	return stopped || !inRow
}

func (r *Recorder) add(rule *Rule, applied, stopped bool, why string) {
	if len(r.Decisions) >= maxDecisions && !r.kept(rule, stopped) {
		r.LeftOut++
		return
	}
	r.Decisions = append(r.Decisions, Decision{
		Rule: rule, At: strings.Join(r.path, ""), Applied: applied, Stopped: stopped, Because: why,
		Code: codeplace.Caller(2), // the rule called a method, and the method called add
	})
}

func repeated(keys []string) string {
	seen := map[string]bool{}
	for _, k := range keys {
		if seen[k] {
			return k
		}
		seen[k] = true
	}
	return ""
}

// names is a list of rows with a verb, such as `Rows "1", "3" are`.
func names(keys []string, one, more string) string {
	if len(keys) == 1 {
		return "Row " + some(keys) + " " + one
	}
	return "Rows " + some(keys) + " " + more
}

func some(keys []string) string {
	shown := make([]string, 0, maxNames)
	for _, k := range keys[:min(len(keys), maxNames)] {
		if len(k) > maxName {
			k = strings.ToValidUTF8(k[:maxName], "") + "…"
		}
		shown = append(shown, quote(k))
	}
	out := strings.Join(shown, ", ")
	if n := len(keys) - maxNames; n > 0 {
		out += fmt.Sprintf(" and %d more", n)
	}
	return out
}

func lower(s string) string {
	if s == "" {
		return ""
	}
	return strings.ToLower(s[:1]) + s[1:]
}

// quote writes a key as a JSON string, and leaves & and < readable.
func quote(key string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(key) // a string always encodes
	return strings.TrimSuffix(b.String(), "\n")
}
