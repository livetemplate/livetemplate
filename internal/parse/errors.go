package parse

import (
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"text/template/parse"

	"github.com/livetemplate/livetemplate/internal/context"
)

// Error is a fault in a template file. Line is 0 when Go gives no line.
type Error struct {
	File string
	Line int
	Msg  string
}

func (e *Error) Error() string {
	if e.Line == 0 {
		return e.File + ": " + e.Msg
	}
	return fmt.Sprintf("%s:%d: %s", e.File, e.Line, e.Msg)
}

// at returns msg as an error at the position of n.
func at(n parse.Node, format string, args ...any) error {
	loc, _ := (*parse.Tree)(nil).ErrorContext(n)
	msg := fmt.Sprintf(format, args...)
	return fileError(errors.New("template: "+loc+": "+msg), msg)
}

// goError matches the errors of text/template and html/template that name a
// place: "template: FILE:LINE: ..." and "html/template:FILE:LINE:COLUMN: ...".
var goError = regexp.MustCompile(`(?s)^(?:template: |html/template:)(.+?):(\d+)(?::\d+)?: (.*)$`)

// fileError gives an error of Go the form of Error. An error with no line gets
// the name of the file that has the page.
func fileError(err error, file string) *Error {
	m := goError.FindStringSubmatch(err.Error())
	if m == nil {
		return &Error{File: file, Msg: err.Error()}
	}
	line, _ := strconv.Atoi(m[2])
	return &Error{File: m[1], Line: line, Msg: m[3]}
}

// runError is an error of html/template, in the words of the template file.
type runError struct {
	msg string
	err error
}

func (e *runError) Error() string { return e.msg }
func (e *runError) Unwrap() error { return e.err }

// runPlace matches an error at a node: "template: FILE:LINE:COLUMN: executing NAME at <NODE>: ...".
var runPlace = regexp.MustCompile(`(?s)^(template: ((.+?):(\d+):(\d+)): executing .+? at )<(.*?)>: (.*)$`)

// These match what bind wrote, in the node of an error and in its message.
var (
	fieldOfState = regexp.MustCompile(`^\$?\.State\.`)
	callOfState  = regexp.MustCompile(`^\(?\$\.Call(?:For)?\b`)
	callError    = regexp.MustCompile(`^error calling Call(?:For)?:`)
	boundText    = regexp.MustCompile(`^((?:error calling call: )?(?:non-function |wrong number of args for )|can't give argument to non-function )(?:(\$?)\.State\.|\$\.Call "(\w+)")`)
)

// runError gives an error of a run the name that the developer wrote. The page
// that ran has the names of bind in its place.
func (p *Program) runError(err error, state reflect.Type) error {
	m := runPlace.FindStringSubmatch(err.Error())
	if m == nil {
		return err
	}
	line, _ := strconv.Atoi(m[4])
	column, _ := strconv.Atoi(m[5])
	// The nodes at one position are a name, and the command that starts with it.
	command := strings.Contains(m[6], " ")
	var name []string
	var written string
	var pos parse.Pos
	find := func(n parse.Node) {
		if n.Position() != pos {
			return
		}
		switch n := n.(type) {
		case *parse.FieldNode:
			name = n.Ident
		case *parse.VariableNode:
			name = n.Ident[1:]
		case *parse.ChainNode:
			name = n.Field
		case *parse.DotNode, *parse.IdentifierNode, *parse.CommandNode:
		default:
			return
		}
		if text := n.String(); written == "" || command == (len(text) > len(written)) {
			written = text
		}
	}
	for _, d := range p.composer.defs {
		if d.file.Name == m[3] {
			pos = d.file.position(line, column)
			visit(d.Root, find)
		}
	}
	if written == "" {
		written = m[6]
	}
	msg := boundText.ReplaceAllString(m[7], "$1$2.$3")
	switch {
	case len(name) == 0:
	case callOfState.MatchString(m[6]):
		if nothing, ok := strings.CutPrefix(msg, "error calling CallFor: "+context.NilValue); ok {
			msg = context.NilValue + nothing
		} else {
			msg = callError.ReplaceAllLiteralString(msg, "error calling "+name[0]+":")
		}
	case fieldOfState.MatchString(m[6]):
		for _, says := range []string{"can't evaluate field %s in type ", "%s is an unexported field of struct type "} {
			says = fmt.Sprintf(says, name[0])
			msg = strings.Replace(msg, says+"interface {}", says+state.String(), 1)
		}
	}
	place := strings.Replace(m[1], strconv.Quote(updateName), strconv.Quote(p.name), 1)
	return &runError{msg: place + "<" + written + ">: " + msg, err: err}
}

// position returns the position of a line and a column of the file.
func (f *file) position(line, column int) parse.Pos {
	start := 0
	for range line - 1 {
		start += strings.Index(f.Text[start:], "\n") + 1
	}
	return parse.Pos(start + column)
}
