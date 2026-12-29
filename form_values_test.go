package livetemplate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"mime/multipart"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-playground/validator/v10"
	"github.com/gorilla/websocket"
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
		{"10", 10, 10, true},
		{" 10 ", 10, 10, true},
		{"007", 7, 7, true},
		{"+4412", 4412, 4412, true},
		{"1e3", 1000, 1000, true},
		{" 1E3\n", 1000, 1000, true},
		{"10.0", 10, 10, true},
		{"1.50", 0, 1.5, true},
		{"1e400", 0, 0, true},
		{"12345678901234567890", 0, 12345678901234567890, true},
		{"9007199254740993", 9007199254740993, 9007199254740992, true},
		{"9.007199254740993e18", 9007199254740993000, 9.007199254740993e18, true},
		{"9007199254740993.0", 9007199254740993, 9007199254740992, true},
		{"9223372036854775807.0", math.MaxInt64, math.MaxInt64, true},
		{"-1.20e1", -12, -12, true},
		{"0.0070e3", 7, 7, true},
		{"4.00000000000000000001", 0, 4, true},
		{"2.99999999999999999999", 0, 3, true},
		{"1e-400", 0, 0, true},
		{"-0.0", 0, 0, true},
		{"0e999999999999", 0, 0, true},
		{"1e999999999999", 0, 0, true},
		{"0x10", 0, 0, true},
		{"nan", 0, 0, true},
		{"1", 1, 1, true},
		{"0", 0, 0, false},
		{"true", 0, 0, true},
		{" a ", 0, 0, true},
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

type valuesForm struct {
	S string
	I int
	F float64
	B bool
	L []string
	N []int
	D formDay
	E []formDay
	P *formDay
}

// formDay reads its own text, as the type of an id can do.
type formDay uint8

func (d *formDay) UnmarshalText(b []byte) error {
	*d = formDay(1 + slices.Index([]string{"open", "shut"}, string(b)))
	if *d == 0 {
		return fmt.Errorf("unknown day %q", b)
	}
	return nil
}

// valuesController binds each action to a valuesForm.
type valuesController struct {
	got valuesForm
	err error
}

func (c *valuesController) Save(state bindFormState, ctx *Context) (bindFormState, error) {
	c.got = valuesForm{}
	c.err = ctx.Bind(&c.got)
	return state, nil
}

// TestFormValues sends each kind of field as the client does and as a form without
// JavaScript does. Bind gives the same Go value.
func TestFormValues(t *testing.T) {
	c := &valuesController{}
	srv := httptest.NewServer(Must(New("values", WithParseText(`<form name="save" method="POST"></form>`))).Handle(c, AsState(&bindFormState{})))
	defer srv.Close()
	ws := connectWS(t, wsDialURL(srv, "/"))
	defer func() {
		if err := ws.Close(); err != nil {
			t.Error(err)
		}
	}()

	post := func(contentType, body string) error {
		resp, err := stdlibClient(t).Post(srv.URL, contentType, strings.NewReader(body))
		if err == nil {
			err = resp.Body.Close()
		}
		return err
	}
	multi := func(fields url.Values) error {
		var body strings.Builder
		form := multipart.NewWriter(&body)
		for name, values := range fields {
			for _, value := range values {
				if err := form.WriteField(name, value); err != nil {
					return err
				}
			}
		}
		return errors.Join(form.Close(), post(form.FormDataContentType(), body.String()))
	}

	day := formDay(1)
	for _, tc := range []struct {
		name   string
		sent   any      // by the client
		plain  []string // by a form without JavaScript
		fields string   // the Go types for this kind of field
		want   valuesForm
	}{
		{"a text", " Rome ", []string{" Rome "}, "SL", valuesForm{S: " Rome ", L: []string{" Rome "}}},
		{"an empty text", "", []string{""}, "SIFB", valuesForm{}},
		{"a number", "1e1", []string{"1e1"}, "SIFN", valuesForm{S: "1e1", I: 10, F: 10, N: []int{10}}},
		{"a date", "2026-12-26", []string{"2026-12-26"}, "S", valuesForm{S: "2026-12-26"}},
		{"a checkbox, ticked", true, []string{"on"}, "B", valuesForm{B: true}},
		{"a checkbox, not ticked", false, nil, "SIFBLNDEP", valuesForm{}},
		{"a checkbox with a value", "gold", []string{"gold"}, "SBL", valuesForm{S: "gold", B: true, L: []string{"gold"}}},
		{"a checkbox with a number", "61977923", []string{"61977923"}, "SIFBLN",
			valuesForm{S: "61977923", I: 61977923, F: 61977923, B: true, L: []string{"61977923"}, N: []int{61977923}}},
		{"a checkbox with 0", "0", []string{"0"}, "SIFBLN", valuesForm{S: "0", L: []string{"0"}, N: []int{0}}},
		{"a checkbox with a type of its own", "open", []string{"open"}, "DEP", valuesForm{D: day, E: []formDay{day}, P: &day}},
		{"checkboxes, all ticked", []string{"1", "2"}, []string{"1", "2"}, "LN", valuesForm{L: []string{"1", "2"}, N: []int{1, 2}}},
		{"checkboxes, one ticked", []string{"2"}, []string{"2"}, "LN", valuesForm{L: []string{"2"}, N: []int{2}}},
		{"a select with an empty choice", []string{""}, []string{""}, "L", valuesForm{L: []string{""}}},
	} {
		sent, plain := map[string]any{}, url.Values{}
		for _, field := range strings.Split(tc.fields, "") {
			sent[field] = tc.sent
			if tc.plain != nil {
				plain[field] = tc.plain
			}
		}
		data, err := json.Marshal(sent)
		if err != nil {
			t.Fatal(err)
		}
		message := fmt.Sprintf(`{"action":"save","data":%s}`, data)
		plain.Set("lvt-action", "save")
		for way, send := range map[string]func() error{
			"a WebSocket": func() error {
				err := errors.Join(ws.SetReadDeadline(time.Now().Add(5*time.Second)), ws.WriteMessage(websocket.TextMessage, []byte(message)))
				if err == nil {
					_, _, err = ws.ReadMessage()
				}
				return err
			},
			"JSON":                          func() error { return post("application/json", message) },
			"a form with a file, by client": func() error { return multi(url.Values{"lvt-action": {"save"}, "data": {string(data)}}) },
			"a plain form":                  func() error { return post("application/x-www-form-urlencoded", plain.Encode()) },
			"a plain form with a file":      func() error { return multi(plain) },
		} {
			c.got, c.err = valuesForm{S: "not called"}, nil
			if err := send(); err != nil {
				t.Fatal(err)
			}
			if c.err != nil || !reflect.DeepEqual(c.got, tc.want) {
				t.Errorf("%s, by %s: %+v, %v\nwant %+v", tc.name, way, c.got, c.err, tc.want)
			}
		}
	}
}

// TestRequiredCheckbox: false from the client does not fill a required field, as the
// field that a plain form leaves out.
func TestRequiredCheckbox(t *testing.T) {
	type form struct {
		S string   `validate:"required"`
		I int      `validate:"required"`
		B bool     `validate:"required"`
		L []string `validate:"required"`
		P *string  `validate:"required"`
	}
	fields := []string{"S", "I", "B", "L", "P"}
	unticked, ticked := map[string]any{}, map[string]any{}
	for _, field := range fields {
		unticked[field], ticked[field] = false, "5"
	}
	for _, data := range []map[string]any{unticked, {}} {
		var errs MultiError
		err := newActionData(data).BindAndValidate(&form{}, validator.New())
		if !errors.As(err, &errs) || len(errs) != len(fields) {
			t.Errorf("%v: %v", data, err)
		}
	}
	if err := newActionData(ticked).BindAndValidate(&form{}, validator.New()); err != nil {
		t.Error(err)
	}

	schema := ExtractFormSchema([]string{`<form><input id="ok" type="checkbox" name="ok" required>` +
		`<input type="checkbox" name="task" value="61977923" required></form>`})
	validate := func(data map[string]any) error {
		return NewContext(context.Background(), "save", data).WithFormSchema(schema).ValidateForm()
	}
	// The client sends false or an empty list. A form without JavaScript sends nothing.
	for _, data := range []map[string]any{{"ok": false, "task": false}, {"ok": false, "task": []any{}}, {}} {
		var errs MultiError
		if err := validate(data); !errors.As(err, &errs) || len(errs) != 2 {
			t.Errorf("%v: %v", data, err)
		}
	}
	for _, data := range []map[string]any{{"ok": true, "task": "61977923"}, {"ok": "on", "task": []any{"61977923"}}} {
		if err := validate(data); err != nil {
			t.Errorf("%v: %v", data, err)
		}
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
