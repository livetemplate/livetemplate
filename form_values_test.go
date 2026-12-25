package livetemplate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/go-playground/validator/v10"
)

// asSent returns the data of an action after it went over the socket.
func asSent(t *testing.T, data map[string]any) *ActionData {
	t.Helper()
	b, err := json.Marshal(map[string]any{"action": "save", "data": data, "n": 1})
	if err != nil {
		t.Fatal(err)
	}
	msg, err := parseActionFromWebSocket(b)
	if err != nil {
		t.Fatal(err)
	}
	return newActionData(msg.Data)
}

// TestFormValuesAsText: the client sends the value of a field as typed. A handler
// gets this text, and a number when it asks for one.
func TestFormValuesAsText(t *testing.T) {
	type form struct {
		I int
		U uint
		F float64
		B bool
		S string
		P *int
	}
	for _, c := range []struct {
		typed string
		i     int
		f     float64
		b     bool
	}{
		{"10", 10, 10, false},
		{" 10 ", 10, 10, false},
		{"007", 7, 7, false},
		{"+4412", 4412, 4412, false},
		{"1e3", 1000, 1000, false},
		{" 1E3\n", 1000, 1000, false},
		{"10.0", 10, 10, false},
		{"1.50", 0, 1.5, false},
		{"1e400", 0, 0, false},
		{"12345678901234567890", 0, 12345678901234567890, false},
		{"9007199254740993", 9007199254740993, 9007199254740992, false},
		{"9.007199254740993e18", 9007199254740993000, 9.007199254740993e18, false},
		{"9007199254740993.0", 9007199254740993, 9007199254740992, false},
		{"9223372036854775807.0", math.MaxInt64, math.MaxInt64, false},
		{"-1.20e1", -12, -12, false},
		{"0.0070e3", 7, 7, false},
		{"4.00000000000000000001", 0, 4, false},
		{"2.99999999999999999999", 0, 3, false},
		{"1e-400", 0, 0, false},
		{"-0.0", 0, 0, false},
		{"0e999999999999", 0, 0, false},
		{"1e999999999999", 0, 0, false},
		{"0x10", 0, 0, false},
		{"nan", 0, 0, false},
		{"1", 1, 1, true},
		{"0", 0, 0, false},
		{"true", 0, 0, true},
		{" a ", 0, 0, false},
		{"   ", 0, 0, false},
		{"", 0, 0, false},
	} {
		t.Run(fmt.Sprintf("%q", c.typed), func(t *testing.T) {
			data := asSent(t, map[string]any{"v": c.typed})
			if s, ok := data.Get("v").(string); !ok || s != c.typed || data.GetString("v") != c.typed {
				t.Errorf("the handler gets %#v and %q", data.Get("v"), data.GetString("v"))
			}
			if i := data.GetInt("v"); i != c.i {
				t.Errorf("GetInt gives %d, want %d", i, c.i)
			}
			if f := data.GetFloat("v"); f != c.f {
				t.Errorf("GetFloat gives %v, want %v", f, c.f)
			}
			if b := data.GetBool("v"); b != c.b {
				t.Errorf("GetBool gives %v, want %v", b, c.b)
			}

			// Bind refuses a text that is no number, and leaves out an empty one.
			bind := func(field string) (f form, ok bool) {
				return f, asSent(t, map[string]any{field: c.typed}).Bind(&f) == nil
			}
			empty := strings.TrimSpace(c.typed) == ""
			_, isInt := data.GetIntOk("v")
			if f, ok := bind("I"); ok != (isInt || empty) || f.I != c.i {
				t.Errorf("Bind gives %d, %v", f.I, ok)
			}
			if f, ok := bind("P"); ok != (isInt || empty) || ok && !empty && *f.P != c.i || empty && f.P != nil {
				t.Errorf("Bind gives the pointer %v, %v", f.P, ok)
			}
			// As before, a uint field takes no sign.
			isUint := isInt && !strings.HasPrefix(c.typed, "+") && !strings.HasPrefix(c.typed, "-")
			if f, ok := bind("U"); ok != (isUint || empty || strings.Contains(c.typed, "890")) || ok && isUint && f.U != uint(c.i) {
				t.Errorf("Bind gives %d, %v", f.U, ok)
			}
			if f, _ := bind("F"); f.F != c.f {
				t.Errorf("Bind gives %v, want %v", f.F, c.f)
			}
			if f, _ := bind("B"); f.B != c.b {
				t.Errorf("Bind gives %v, want %v", f.B, c.b)
			}
			if f, _ := bind("S"); f.S != c.typed {
				t.Errorf("Bind gives %q", f.S)
			}
		})
	}

	// A button and a data-* attribute still send the type that the client guessed.
	data := asSent(t, map[string]any{"value": 10, "ok": true})
	if data.Get("value") != 10.0 || data.GetInt("value") != 10 || data.GetString("value") != "10" || !data.GetBool("value") || data.Get("ok") != true {
		t.Errorf("the handler gets %#v", data.Raw())
	}
	for _, typed := range []string{"4.00000000000000000001", "1e-400"} {
		if i, ok := asSent(t, map[string]any{"v": typed}).GetIntOk("v"); ok {
			t.Errorf("GetIntOk rounds %s to %d", typed, i)
		}
	}
	if i, ok := floatToIntOk(math.MaxInt64); ok { // this float is one more than the largest int
		t.Errorf("2^63 is %d", i)
	}
}

func TestFormRulesReadText(t *testing.T) {
	schema := ExtractFormSchema([]string{`<form><input name="n" type="number" min="2" max="5"><input name="title" required></form>`})
	for n, want := range map[string]string{" 10 ": "at most", "1e3": "at most", " 1 ": "at least", " 3 ": "", "": "", "  ": "",
		"inf": "must be a number", "-inf": "must be a number", "0x1p4": "must be a number", "1,000": "must be a number",
		"1e400": "must be a number", "abc": "must be a number"} {
		ctx := NewContext(context.Background(), "save", map[string]any{"n": n, "title": "x"}).WithFormSchema(schema)
		if err := fmt.Sprint(ctx.ValidateForm()); !strings.Contains(err, want) || want == "" && err != "<nil>" {
			t.Errorf("%q: %s, want %q", n, err, want)
		}
	}
	// Fields that share a name arrive as a list, which has no one number.
	ctx := NewContext(context.Background(), "save", map[string]any{"n": []any{"3", "4"}, "title": "x"}).WithFormSchema(schema)
	if err := ctx.ValidateForm(); err != nil {
		t.Errorf("a list: %v", err)
	}
	ctx = NewContext(context.Background(), "save", map[string]any{"title": "   "}).WithFormSchema(schema)
	if err := ctx.ValidateForm(); err == nil {
		t.Error("three spaces fill a required field")
	}
	if got := ctx.GetString("title"); got != "   " {
		t.Errorf("the text is now %q", got)
	}
}

// TestSpacesAreNotEnough: a required field refuses a text of only spaces. The
// other rules see the text as typed, because the handler gets that.
func TestSpacesAreNotEnough(t *testing.T) {
	type address struct {
		City string `validate:"required"`
	}
	type form struct {
		Title string `validate:"required"`
		Note  string `validate:"max=5"`
		Code  string `validate:"required,min=5"`
		Owner string `validate:"required"` // the handler sets it
		Home  *address
		Rows  []address `validate:"dive"`
	}
	home := &address{}
	f := form{Owner: "me", Home: home}
	data := map[string]any{
		"Title": "   ", "Note": strings.Repeat(" ", 9), "Code": " \t", "Home": map[string]any{"City": " "},
		"Rows": []any{map[string]any{"City": "Rome"}, map[string]any{"City": "  "}},
	}
	err := newActionData(data).BindAndValidate(&f, validator.New())
	var errs MultiError
	if !errors.As(err, &errs) {
		t.Fatalf("the error is %v", err)
	}
	got := map[string]string{}
	for _, e := range errs {
		got[e.Field] += e.Message + ";"
	}
	want := map[string]string{
		"title": "Title is required;", "note": "Note must be at most 5 characters;", "code": "Code is required;", "city": "City is required;City is required;",
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
	if f.Title != "   " || f.Code != " \t" || f.Home != home || home.City != " " || f.Rows[1].City != "  " || data["Title"] != "   " {
		t.Errorf("the state has %+v, %+v", f, home)
	}

	// The validator reports only the first rule that fails, also when it is not required.
	type late struct {
		Name string `validate:"min=2,required"`
		Size string `validate:"gte=1,required"`
		Gap  string `validate:"min=2"`
		Home struct {
			City string `validate:"min=2,required"`
		}
		Rows []address `validate:"required,dive"`
		Tags []string  `validate:"required,dive,min=2"`
		Refs []string  `validate:"dive,min=2,required"`
		Note string    `validate:"min=2,required"`
	}
	err = newActionData(map[string]any{
		"Name": "   ", "Size": " ", "Gap": "   ", "Home": map[string]any{"City": "  "}, "Rows": []any{},
		"Tags": []any{"  "}, "Refs": []any{"  ", "ab"},
	}).BindAndValidate(&late{}, validator.New())
	const wantLate = "name: Name is required; size: Size is required; city: City is required; refs[0]: Refs[0] is required; note: Note must be at least 2 characters"
	if fmt.Sprint(err) != wantLate {
		t.Errorf("got  %v\nwant %s", err, wantLate)
	}

	full := map[string]any{"Title": " a ", "Code": "12345", "Home": map[string]any{"City": "Rome"}}
	f = form{Owner: "me"}
	if err := newActionData(full).BindAndValidate(&f, validator.New()); err != nil || f.Title != " a " {
		t.Errorf("%v, title %q", err, f.Title)
	}
}
