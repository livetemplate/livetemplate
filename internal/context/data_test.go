package context

import "testing"

type dataState struct{ N int }

func (s *dataState) Set() string { s.N = 9; return "" }

func TestNewData(t *testing.T) {
	messages := NewTemplateContext(nil, false)
	state := dataState{N: 1}

	if d := NewData(&state, messages); d.State != any(&state) || d.Lvt != messages {
		t.Errorf("a pointer is not the state itself: %+v", d)
	}
	d := NewData(state, nil)
	if _, err := d.Call("Set"); err != nil || state.N != 1 || d.Lvt == nil {
		t.Errorf("a method changes the struct of the caller, or a page has no lvt: %+v, %v", state, err)
	}
	if got, ok := NewData((*dataState)(nil), nil).State.(*dataState); !ok || got == nil {
		t.Errorf("a nil pointer gives %T", got)
	}
	if got := NewData(7, nil).State; got != 7 {
		t.Errorf("a number gives %v", got)
	}
}
