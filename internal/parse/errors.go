package parse

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"text/template/parse"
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
