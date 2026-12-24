package inspect

import (
	"flag"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "write the table of lines into the roadmap")

const roadmap = "../docs/plans/update-flow/details/roadmap.md"

func TestLinesHaveOneField(t *testing.T) {
	byPath := map[string]string{}
	kinds := map[string]int{}
	byMilestone := map[string]int{}
	for _, l := range Lines() {
		if other, ok := byPath[l.Path]; ok {
			t.Errorf("%q and %q both name %s", l.Name, other, l.Path)
		}
		byPath[l.Path] = l.Name
		kind, err := partKind(l.Path)
		if err != nil {
			t.Errorf("%s: %v", l.Name, err)
		}
		kinds[kind]++
		byMilestone[l.Milestone]++
	}
	if want := map[string]int{"Data": 13, "Rules": 23, "Check": 6, "Record": 10}; !reflect.DeepEqual(kinds, want) {
		t.Errorf("lines by kind: %v, want %v", kinds, want)
	}
	if want := map[string]int{"M0b": 4, "M2": 19, "M3a": 4, "M3b": 7, "M4a": 6, "M4b": 5, "M5": 7}; !reflect.DeepEqual(byMilestone, want) {
		t.Errorf("lines by milestone: %v, want %v", byMilestone, want)
	}
	for _, m := range Milestones() {
		delete(byMilestone, m.ID)
	}
	if len(byMilestone) > 0 {
		t.Errorf("Milestones() does not have %v", byMilestone)
	}

	// Each Part directly on Record is a line, so a new one needs a row.
	record := reflect.TypeFor[Record]()
	for i := range record.NumField() {
		f := record.Field(i)
		if _, ok := byPath[f.Name]; isPart(f.Type) && !ok {
			t.Errorf("Record.%s has no line", f.Name)
		}
	}
}

// partKind finds the Part that path names and says where it is: "Record",
// "Data", "Rules" or "Check".
func partKind(path string) (string, error) {
	seg := strings.Split(path, ".")
	typ, kind := reflect.TypeFor[Record](), "Record"
	for len(seg) > 0 {
		f, ok := typ.FieldByName(seg[0])
		if !ok {
			return "", fmt.Errorf("%s has no field %s", typ, seg[0])
		}
		if typ != reflect.TypeFor[Record]() {
			kind = f.Name
		}
		typ, seg = f.Type, seg[1:]
		if typ.Kind() == reflect.Map {
			if len(seg) == 0 || seg[0] == "" {
				return "", fmt.Errorf("%s names no key of %s", path, f.Name)
			}
			typ, seg = typ.Elem(), seg[1:]
		}
	}
	if !isPart(typ) {
		return "", fmt.Errorf("%s is a %s, not a Part", path, typ)
	}
	return kind, nil
}

func isPart(t reflect.Type) bool {
	return t.PkgPath() == reflect.TypeFor[Record]().PkgPath() && strings.HasPrefix(t.Name(), "Part[")
}

func TestDoneMilestoneHasNoRedLine(t *testing.T) {
	if red := redDone(Milestones(), Lines()); len(red) > 0 {
		t.Errorf("red lines of a milestone that is done: %v", red)
	}

	ms, lines := Milestones(), Lines()
	i := slices.IndexFunc(lines, func(l Line) bool { return l.Milestone == ms[0].ID })
	lines[i].Green = false
	if got := redDone(ms, lines); !ms[0].Done || len(got) != 1 || got[0].Name != lines[i].Name {
		t.Errorf("a done %s with one red line gives %v, want that line", ms[0].ID, got)
	}
}

func redDone(ms []Milestone, lines []Line) []Line {
	done := map[string]bool{}
	for _, m := range ms {
		done[m.ID] = m.Done
	}
	var red []Line
	for _, l := range lines {
		if done[l.Milestone] && !l.Green {
			red = append(red, l)
		}
	}
	return red
}

func TestRoadmapTable(t *testing.T) {
	const start, end = "<!-- lines:start -->\n", "<!-- lines:end -->"
	src, err := os.ReadFile(roadmap)
	if err != nil {
		t.Fatal(err)
	}
	before, rest, ok1 := strings.Cut(string(src), start)
	got, after, ok2 := strings.Cut(rest, end)
	if !ok1 || !ok2 {
		t.Fatalf("%s has no block between %q and %q", roadmap, start, end)
	}
	want := markdownTable(Milestones(), Lines())
	if got == want {
		return
	}
	if !*update {
		t.Fatalf("the table in %s is old. Run: go test ./inspect -run TestRoadmapTable -update\ngot:\n%s\nwant:\n%s", roadmap, got, want)
	}
	if err := os.WriteFile(roadmap, []byte(before+start+want+end+after), 0o644); err != nil {
		t.Fatal(err)
	}
}

func markdownTable(ms []Milestone, lines []Line) string {
	cell := func(names []string) string {
		c, last := fmt.Sprint(len(names)), ""
		for _, n := range names {
			if stage, part, ok := strings.Cut(n, ": "); ok && stage == last {
				c += ", " + part
			} else {
				c, last = c+". "+n, stage
			}
		}
		return c
	}
	var b strings.Builder
	b.WriteString("| Milestone | Green | Red |\n|---|---|---|\n")
	for _, m := range ms {
		var green, red []string
		for _, l := range lines {
			switch {
			case l.Milestone != m.ID:
			case l.Green:
				green = append(green, l.Name)
			default:
				red = append(red, l.Name)
			}
		}
		fmt.Fprintf(&b, "| %s | %s | %s |\n", m.ID, cell(green), cell(red))
	}
	return b.String()
}
