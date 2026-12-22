// Package codeplace tells which code of this module calls.
package codeplace

import (
	"path"
	"runtime"
	"strings"
	"sync"
)

const module = "github.com/livetemplate/livetemplate"

// Place is a line of this module. File is the path from the root of the
// module, also when the program was built in another folder. A method is
// Type.Method.
type Place struct {
	File, Func string
	Line       int
}

var known sync.Map // program counter to Place

// Caller returns the place of a call. skip is the number of functions between
// the function that calls Caller and that place: 0 is the call of this
// function, and 1 is its caller.
func Caller(skip int) Place {
	var pc [1]uintptr
	if runtime.Callers(skip+2, pc[:]) == 0 {
		return Place{}
	}
	if p, ok := known.Load(pc[0]); ok {
		return p.(Place)
	}
	frame, _ := runtime.CallersFrames(pc[:]).Next()
	p := placeOf(frame)
	known.Store(pc[0], p)
	return p
}

func placeOf(frame runtime.Frame) Place {
	name := strings.TrimPrefix(frame.Function, module) // "/internal/diff.compareSlot" or ".(*Template).buildTree"
	dir, fn, _ := strings.Cut(name[strings.LastIndex(name, "/")+1:], ".")
	dir = strings.TrimPrefix(name[:strings.LastIndex(name, "/")+1]+dir, "/")
	fn = strings.NewReplacer("(*", "", ")", "").Replace(fn)
	if i := strings.Index(fn, ".func"); i > 0 { // a function in a function
		fn = fn[:i]
	}
	return Place{File: path.Join(dir, path.Base(frame.File)), Func: fn, Line: frame.Line}
}
