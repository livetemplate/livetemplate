package inspect

// Milestone is a step of docs/plans/update-flow/details/roadmap.md that turns
// lines green. When it is Done, none of its lines can be red.
type Milestone struct {
	ID   string
	Done bool
}

// Line is one row of the contract. Path names one Part of a Record, such as
// "Stages.diff.Rules.l". A green line gets all its data from core or the
// client, equal to the expected answer.
type Line struct {
	Name, Path, Milestone string
	Green                 bool
}

// Milestones returns the milestones that have lines, in their order.
func Milestones() []Milestone {
	return []Milestone{{ID: "M0b", Done: true}, {ID: "M2", Done: true}, {ID: "M3a", Done: true}, {ID: "M3b", Done: true}, {ID: "M4a"}, {ID: "M4b", Done: true}, {ID: "M5"}}
}

// Lines returns the 52 lines of the contract, in the order of an update.
func Lines() []Line {
	return []Line{
		green(value("click", "M0b")), rules("click", "e", "M5"), rules("click", "g", "M5"),
		green(value("up", "M0b")), rules("up", "s", "M5"),
		green(value("action", "M5")), green(rules("action", "m", "M5")), green(rules("action", "r", "M5")),
		green(value("data", "M3a")), green(rules("data", "d", "M3a")),
		green(value("build", "M2")), green(rules("build", "n", "M3b")), green(rules("build", "k", "M3b")), green(check("build", "M3a")),
		green(value("diff", "M2")), green(rules("diff", "c", "M2")), green(rules("diff", "x", "M2")), green(rules("diff", "l", "M2")), green(rules("diff", "j", "M2")), green(check("diff", "M3b")),
		green(value("encode", "M0b")), green(rules("encode", "i", "M3b")), green(check("encode", "M3b")),
		green(value("retain", "M2")), green(rules("retain", "p", "M2")), green(rules("retain", "q", "M2")),
		green(value("down", "M0b")), green(rules("down", "t", "M5")),
		green(value("decode", "M4a")), green(rules("decode", "o", "M4a")),
		green(value("merge", "M4a")), green(rules("merge", "u", "M4a")), green(rules("merge", "v", "M4a")), green(check("merge", "M4a")),
		green(value("render", "M4b")), green(rules("render", "w", "M4b")), green(check("render", "M4b")),
		green(value("patch", "M2")), green(rules("patch", "y", "M2")), green(rules("patch", "z", "M2")), green(rules("patch", "h", "M4b")), green(check("patch", "M4b")),
		{Name: "slot names", Path: "Slots", Milestone: "M3a", Green: true},
		{Name: "page before", Path: "Before", Milestone: "M2", Green: true},
		{Name: "page after", Path: "After", Milestone: "M2", Green: true},
		{Name: "correct page", Path: "Correct", Milestone: "M2", Green: true},
		{Name: "verdict", Path: "Verdict", Milestone: "M2", Green: true},
		{Name: "sizes", Path: "Sizes", Milestone: "M2", Green: true},
		{Name: "update number", Path: "Number", Milestone: "M2", Green: true},
		{Name: "unchanged bytes", Path: "Unchanged", Milestone: "M2", Green: true},
		{Name: "reason of a fault", Path: "Fault", Milestone: "M3b", Green: true},
		{Name: "reason of extra data", Path: "Extra", Milestone: "M3b", Green: true},
	}
}

func green(l Line) Line {
	l.Green = true
	return l
}

func value(stage, milestone string) Line {
	return Line{Name: stage + ": value", Path: "Stages." + stage + ".Data", Milestone: milestone}
}

func rules(stage, list, milestone string) Line {
	return Line{Name: stage + ": rules " + list, Path: "Stages." + stage + ".Rules." + list, Milestone: milestone}
}

func check(stage, milestone string) Line {
	return Line{Name: stage + ": check", Path: "Stages." + stage + ".Check", Milestone: milestone}
}
