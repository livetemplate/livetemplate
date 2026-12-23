package context

import (
	"errors"
	"reflect"
)

// Data is what a template reads in one update: the state of the app, and the
// framework's own values under lvt. Compile writes each template so that it reads
// a Data. So its exported names are part of the templates.
type Data struct {
	State any // what $ is in a template, never nil
	Lvt   *TemplateContext

	made   made // for a record
	dot    reflect.Value
	called map[string]reflect.Value // what the methods of the state gave
}

// none is the state of a page without one. It is empty, and it shows nothing.
type none map[string]any

func (none) String() string { return "" }

// made is how NewData made State.
type made uint8

const (
	asItIs made = iota
	ofNothing
	ofNil
	ofStruct
)

// NewData returns the data of one update.
func NewData(state any, lvt *TemplateContext) *Data {
	if lvt == nil {
		lvt = &TemplateContext{}
	}
	how := asItIs
	switch v := reflect.ValueOf(state); {
	case !v.IsValid():
		how, state = ofNothing, none{}
	case v.Kind() == reflect.Pointer && v.IsNil():
		how, state = ofNil, reflect.New(v.Type().Elem()).Interface()
	case v.Kind() == reflect.Struct:
		// A method with a pointer receiver needs a pointer.
		p := reflect.New(v.Type())
		p.Elem().Set(v)
		how, state = ofStruct, p.Interface()
	}
	return &Data{State: state, Lvt: lvt, made: how, called: map[string]reflect.Value{}}
}

// With returns the data for a template that is called with dot. A reflect.Value
// keeps the address of a row, which a method with a pointer receiver needs.
func (d *Data) With(dot reflect.Value) *Data {
	called := *d
	called.dot = dot
	return &called
}

// Dot is the value that the template was called with.
func (d *Data) Dot() reflect.Value { return d.dot }

// Call returns what a method of the state gives. The method runs when the first
// part of the page needs it, and one time in an update. After an error or a panic
// html/template stops, so nothing asks again.
func (d *Data) Call(name string) (reflect.Value, error) {
	if v, ok := d.called[name]; ok {
		return v, nil
	}
	out := reflect.ValueOf(d.State).MethodByName(name).Call(nil)
	if len(out) == 2 && !out[1].IsNil() {
		return out[0], out[1].Interface().(error)
	}
	d.called[name] = out[0]
	return out[0], nil
}

// NilValue starts the error of Go for a name of a nil value.
const NilValue = "nil pointer evaluating interface {}."

// CallFor is Call for a template that reads field of the value. Go gives an error
// when the value is nil.
func (d *Data) CallFor(name, field string) (reflect.Value, error) {
	v, err := d.Call(name)
	if err == nil && v.IsNil() {
		err = errors.New(NilValue + field)
	}
	return v, err
}

// Rule returns the rule of list d that made State, and why.
func (d *Data) Rule() (id, because string) {
	switch d.made {
	case ofNothing:
		return "d1", "There is no state."
	case ofNil:
		return "d1", "State is an empty pointer."
	case ofStruct:
		return "d2", "State is a struct."
	}
	kind := reflect.TypeOf(d.State).Kind()
	if kind == reflect.Pointer {
		return "d3", "State is a pointer."
	}
	return "d3", "State is a " + kind.String() + "."
}

// Read returns what the template got for a name of the state, and calls nothing.
// It returns false for a method that did not run in this update.
func (d *Data) Read(name string) (any, bool) {
	if v, ok := d.called[name]; ok {
		return valueOf(v)
	}
	if name == "." {
		return d.State, true
	}
	v := reflect.ValueOf(d.State)
	if v.MethodByName(name).IsValid() {
		return nil, false
	}
	for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
		v = v.Elem()
	}
	switch v.Kind() {
	case reflect.Struct:
		if f, ok := v.Type().FieldByName(name); ok && f.IsExported() {
			if v, err := v.FieldByIndexErr(f.Index); err == nil {
				return valueOf(v)
			}
		}
	case reflect.Map:
		if key := reflect.ValueOf(name); key.Type().AssignableTo(v.Type().Key()) {
			return valueOf(v.MapIndex(key))
		}
	}
	return nil, false
}

func valueOf(v reflect.Value) (any, bool) {
	if !v.IsValid() || !v.CanInterface() {
		return nil, false
	}
	return v.Interface(), true
}
