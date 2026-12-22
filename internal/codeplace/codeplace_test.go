package codeplace

import (
	"runtime"
	"testing"
)

type caller struct{}

func (*caller) ask() Place { return Caller(0) }

func askFor() Place { return Caller(1) }

func TestCaller(t *testing.T) {
	const file = "internal/codeplace/codeplace_test.go"
	for i := range 2 { // the second time from the cache
		if p := askFor(); p.File != file || p.Func != "TestCaller" || p.Line != 17 {
			t.Errorf("call %d: %+v", i, p)
		}
	}
	if p := (&caller{}).ask(); p.File != file || p.Func != "caller.ask" {
		t.Errorf("a method: %+v", p)
	}
	func() {
		if p := Caller(0); p.Func != "TestCaller" {
			t.Errorf("a function in a function: %+v", p)
		}
	}()
	if p := placeOf(runtime.Frame{Function: module + ".(*Template).buildTree", File: "/home/x/template.go", Line: 3}); p != (Place{"template.go", "Template.buildTree", 3}) {
		t.Errorf("the root package: %+v", p)
	}
}
