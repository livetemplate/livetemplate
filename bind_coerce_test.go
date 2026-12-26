package livetemplate

import (
	"fmt"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

type bindInput struct {
	Name   string   `json:"name"`
	Price  float64  `json:"price"`
	Qty    int      `json:"qty"`
	Zip    string   `json:"zip"`
	Active bool     `json:"active"`
	Big    int64    `json:"big"`
	Count  uint8    `json:"count"`
	Ratio  float32  `json:"ratio"`
	Rebate *float64 `json:"rebate"`
	Stock  *int     `json:"stock"`
	Note   *string  `json:"note"`
}

func bind(t *testing.T, data map[string]interface{}) bindInput {
	t.Helper()
	var in bindInput
	if err := NewActionData(data).Bind(&in); err != nil {
		t.Fatalf("Bind(%v): %v", data, err)
	}
	return in
}

// A decimal typed into a number input reaches Bind as a string whenever
// JavaScript would not print it back the same way: "9.50" prints as "9.5", so
// the client leaves it alone. A no-JS POST sends a string every time.
func TestBind_StringIntoFloatField(t *testing.T) {
	cases := map[string]float64{
		"9.50":   9.5,
		"9.0":    9,
		"10":     10,
		"0.50":   0.5,
		"-1.20":  -1.2,
		"1e3":    1000,
		"1E-2":   0.01,
		".5":     0.5,
		"+2.50":  2.5,
		" 3.10 ": 3.1,
		"29.99":  29.99,
	}
	for text, want := range cases {
		if got := bind(t, map[string]interface{}{"price": text}).Price; got != want {
			t.Errorf("price %q bound as %v, want %v", text, got, want)
		}
	}

	// The client sends these as numbers; they must keep working.
	for _, n := range []float64{29.99, 10, -2.5, 0} {
		if got := bind(t, map[string]interface{}{"price": n}).Price; got != n {
			t.Errorf("price %v bound as %v", n, got)
		}
	}

	if got := bind(t, map[string]interface{}{"ratio": "0.10"}).Ratio; got != 0.1 {
		t.Errorf("float32 ratio bound as %v, want 0.1", got)
	}
}

func TestBind_StringIntoIntField(t *testing.T) {
	in := bind(t, map[string]interface{}{
		"qty":   "01234",
		"big":   "9007199254740993", // above 2^53: the client keeps it a string
		"count": "255",
	})
	if in.Qty != 1234 {
		t.Errorf("qty = %d, want 1234", in.Qty)
	}
	if in.Big != 9007199254740993 {
		t.Errorf("big = %d, want 9007199254740993", in.Big)
	}
	if in.Count != 255 {
		t.Errorf("count = %d, want 255", in.Count)
	}
}

// The client turns "90210" into a number and "true" into a bool without
// knowing the field is a string. A string is never rewritten, so anything
// that would lose characters as a number arrives intact.
func TestBind_StringFieldKeepsItsText(t *testing.T) {
	cases := []struct {
		sent interface{}
		want string
	}{
		{"01234", "01234"},
		{"007", "007"},
		{"9.50", "9.50"},
		{"+15550100", "+15550100"},
		{" padded ", " padded "},
		{float64(90210), "90210"},
		{float64(-42), "-42"},
		{3.14, "3.14"},
		{1e21, "1e+21"},
		{1e-7, "1e-7"},
		{1.5e-7, "1.5e-7"},
		{0.000001, "0.000001"},
		{true, "true"},
		{false, ""}, // an unticked checkbox
		{"false", "false"},
		{int64(7), "7"},
		{uint(7), "7"},
	}
	for _, tc := range cases {
		if got := bind(t, map[string]interface{}{"zip": tc.sent}).Zip; got != tc.want {
			t.Errorf("zip %#v bound as %q, want %q", tc.sent, got, tc.want)
		}
	}
}

func TestBind_BoolField(t *testing.T) {
	cases := map[interface{}]bool{
		true: true, "on": true, "true": true, "1": true, "TRUE": true, float64(1): true, "yes": true, "gold": true, "2": true,
		false: false, "off": false, "false": false, "0": false, float64(0): false, "no": false, " Off ": false, "": false,
	}
	for sent, want := range cases {
		if got := bind(t, map[string]interface{}{"active": sent}).Active; got != want {
			t.Errorf("active %#v bound as %v, want %v", sent, got, want)
		}
	}
}

// An optional number input left empty submits "".
func TestBind_EmptyStringIsAbsent(t *testing.T) {
	in := bind(t, map[string]interface{}{
		"price": "", "qty": " ", "active": "", "count": "", "rebate": "", "stock": "", "zip": "", "note": "",
	})
	want := bindInput{Note: new(string)}
	if !reflect.DeepEqual(in, want) {
		t.Errorf("bound %+v, want %+v", in, want)
	}
}

// An unticked checkbox is false. It empties a field that already has a value, and
// gives a pointer nil, as an absent field does.
func TestBind_False(t *testing.T) {
	type form struct {
		S   string
		I   int
		B   bool
		L   []string
		PS  *string
		PL  *[]int
		PB  *bool
		Any interface{}
		M   map[string]string
		T   bindFlag
		In  []string
		Raw []byte
		Day formDay
		PD  *formDay
		Q   int  `json:",string"`
		QB  bool `json:",string"`
		PQ  *int `json:",string"`
	}
	data := map[string]interface{}{
		"M": map[string]interface{}{"a": false}, "T": false, "In": []interface{}{false, "x"}, "Raw": "Z29sZA==",
	}
	for _, field := range []string{"S", "I", "B", "L", "PS", "PL", "PB", "Any", "Day", "PD", "Q", "QB", "PQ"} {
		data[field] = false
	}
	s, no, day, n := "old", false, formDay(2), 7
	got := form{S: "old", I: 7, B: true, L: []string{"old"}, PS: &s, PL: &[]int{7}, Any: "old", Day: day, PD: &day, Q: 7, QB: true, PQ: &n}
	if err := NewActionData(data).Bind(&got); err != nil {
		t.Fatal(err)
	}
	// Day has only UnmarshalText, which reads no false, so it keeps its value.
	want := form{Day: day, PB: &no, Any: false, M: map[string]string{"a": ""}, T: "false", In: []string{"false", "x"}, Raw: []byte("gold")}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("bound\n %+v\nwant\n %+v", got, want)
	}

	var in struct{ M map[string]int }
	if err := NewActionData(map[string]interface{}{"M": false}).Bind(&in); err == nil {
		t.Error("false is an object")
	}
}

// A text becomes a list only for a field or a map entry, and not inside a list.
func TestBind_OneTextInList(t *testing.T) {
	type tree []tree
	type level uint8
	for _, v := range []interface{}{&struct{ X tree }{}, &struct{ X [][]string }{}, &map[string]tree{}} {
		for _, sent := range []interface{}{"a", []interface{}{"a", "b"}} {
			if err := NewActionData(map[string]interface{}{"X": sent}).Bind(v); err == nil {
				t.Errorf("Bind(%v) gives %+v, want an error", sent, v)
			}
		}
	}

	var in struct {
		M map[string][]string
		L []level
	}
	data := map[string]interface{}{"M": map[string]interface{}{"a": "x"}, "L": "3"}
	if err := NewActionData(data).Bind(&in); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(in.M, map[string][]string{"a": {"x"}}) || !reflect.DeepEqual(in.L, []level{3}) {
		t.Errorf("bound %+v", in)
	}
}

// In a map of bools, an empty text is false, as in a bool field.
func TestBind_MapOfBools(t *testing.T) {
	var got map[string]bool
	err := NewActionData(map[string]interface{}{"a": "", "b": "gold", "c": false}).Bind(&got)
	if want := map[string]bool{"a": false, "b": true, "c": false}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("bound %v, %v, want %v", got, err, want)
	}
}

type (
	bindModel       struct{ X bool }
	bindListModel   struct{ X []string }
	bindTaggedModel struct {
		X []string `json:"X"`
	}
	bindDeepModel struct{ bindModel }
)

// A value is converted for the field that the decoder fills, and not for a field
// with the same name that this one hides.
func TestBind_HiddenField(t *testing.T) {
	type first struct {
		bindModel
		X string
	}
	type last struct {
		X string
		bindListModel
	}
	type deep struct {
		bindDeepModel
		*bindListModel
		X string
	}
	type level struct {
		bindDeepModel
		bindListModel
	}
	type quoted struct {
		bindModel
		X int `json:",string"`
	}
	type tagged struct {
		X string
		bindTaggedModel
	}
	type untagged struct {
		bindTaggedModel
		X string
	}
	type both struct {
		bindModel
		bindListModel
	}
	type upper struct {
		X string
		Y bool `json:"x"`
	}
	for _, tc := range []struct {
		data      map[string]interface{}
		got, want interface{}
	}{
		{map[string]interface{}{"x": "gold"}, &first{}, &first{X: "gold"}},
		{map[string]interface{}{"X": "gold"}, &last{}, &last{X: "gold"}},
		{map[string]interface{}{"X": "gold"}, &deep{}, &deep{X: "gold"}},
		{map[string]interface{}{"X": "gold"}, &level{}, &level{bindListModel: bindListModel{[]string{"gold"}}}},
		{map[string]interface{}{"X": "5"}, &quoted{}, &quoted{X: 5}},
		{map[string]interface{}{"X": "gold"}, &tagged{}, &tagged{bindTaggedModel: bindTaggedModel{[]string{"gold"}}}},
		{map[string]interface{}{"X": "gold"}, &untagged{}, &untagged{X: "gold"}},
		{map[string]interface{}{"X": "gold"}, &both{}, &both{}},
		{map[string]interface{}{"X": "gold", "x": "red"}, &upper{}, &upper{"gold", true}},
		{map[string]interface{}{"X": "gold"}, &upper{}, &upper{X: "gold"}},
	} {
		if err := NewActionData(tc.data).Bind(tc.got); err != nil || !reflect.DeepEqual(tc.got, tc.want) {
			t.Errorf("%v into %T: %+v, %v, want %+v", tc.data, tc.got, tc.got, err, tc.want)
		}
	}
}

type bindFlag string

func (f *bindFlag) UnmarshalJSON(b []byte) error {
	*f = bindFlag(b)
	return nil
}

func TestBind_PointerFields(t *testing.T) {
	in := bind(t, map[string]interface{}{"rebate": "1.50", "stock": "3", "note": float64(12)})
	if in.Rebate == nil || *in.Rebate != 1.5 {
		t.Errorf("rebate = %v, want 1.5", in.Rebate)
	}
	if in.Stock == nil || *in.Stock != 3 {
		t.Errorf("stock = %v, want 3", in.Stock)
	}
	if in.Note == nil || *in.Note != "12" {
		t.Errorf("note = %v, want \"12\"", in.Note)
	}
}

func TestBind_RejectsWhatIsNotANumber(t *testing.T) {
	cases := []map[string]interface{}{
		{"price": "abc"},
		{"price": "9.5.0"},
		{"price": "0x1p-2"},
		{"price": "1_000"},
		{"price": "NaN"},
		{"price": "Infinity"},
		{"qty": "9.50"},
		{"count": "256"},
		{"count": "-1"},
		{"active": []interface{}{"on"}},
	}
	for _, data := range cases {
		var in bindInput
		if err := NewActionData(data).Bind(&in); err == nil {
			t.Errorf("Bind(%v) succeeded with %+v, want an error", data, in)
		}
	}
}

type bindUpper string

func (u *bindUpper) UnmarshalText(b []byte) error {
	*u = bindUpper(strings.ToUpper(string(b)))
	return nil
}

type bindBase struct {
	ID int `json:"id"`
}

func TestBind_Shapes(t *testing.T) {
	type line struct {
		SKU string  `json:"sku"`
		Qty int     `json:"qty"`
		Net float64 `json:"net"`
	}
	type order struct {
		bindBase
		Title    string
		Lines    []line             `json:"lines"`
		Sizes    []int              `json:"sizes"`
		Tags     []string           `json:"tags"`
		Rates    map[string]float64 `json:"rates"`
		Ship     line               `json:"ship"`
		When     time.Time          `json:"when"`
		Code     bindUpper          `json:"code"`
		Quoted   int                `json:"quoted,string"`
		Skipped  int                `json:"-"`
		Anything interface{}        `json:"anything"`
	}

	data := map[string]interface{}{
		"id":    "42",
		"title": float64(7), // no tag: matched by field name, any case
		"lines": []interface{}{
			map[string]interface{}{"sku": float64(100), "qty": "2", "net": "9.50"},
		},
		"sizes":    []interface{}{"1", "02", float64(3)},
		"tags":     []interface{}{float64(1), "b", true},
		"rates":    map[string]interface{}{"vat": "0.20"},
		"ship":     map[string]interface{}{"sku": "s", "qty": "1", "net": "4.00"},
		"when":     "2026-01-02T03:04:05Z",
		"code":     "ab",
		"quoted":   "12",
		"-":        "1",
		"anything": "9.50",
	}
	var got order
	if err := NewActionData(data).Bind(&got); err != nil {
		t.Fatalf("Bind: %v", err)
	}

	want := order{
		bindBase: bindBase{ID: 42},
		Title:    "7",
		Lines:    []line{{SKU: "100", Qty: 2, Net: 9.5}},
		Sizes:    []int{1, 2, 3},
		Tags:     []string{"1", "b", "true"},
		Rates:    map[string]float64{"vat": 0.2},
		Ship:     line{SKU: "s", Qty: 1, Net: 4},
		When:     time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		Code:     "AB",
		Quoted:   12,
		Anything: "9.50",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("bound\n %+v\nwant\n %+v", got, want)
	}

	// Bind works on a copy: the getters still see what was sent.
	if data["id"] != "42" || data["lines"].([]interface{})[0].(map[string]interface{})["net"] != "9.50" {
		t.Errorf("Bind changed the action data: %v", data)
	}

	// A map target has no field types to convert to.
	var loose map[string]interface{}
	if err := NewActionData(map[string]interface{}{"price": "9.50"}).Bind(&loose); err != nil {
		t.Fatalf("Bind into map: %v", err)
	}
	if loose["price"] != "9.50" {
		t.Errorf("map target got %#v, want the string as sent", loose["price"])
	}
}

func TestGetString_ReturnsTheTextTheClientParsed(t *testing.T) {
	cases := map[float64]string{
		456: "456", 3.14: "3.14", -42: "-42", 0: "0",
		9007199254740991: "9007199254740991",
		1e21:             "1e+21",
		1e-7:             "1e-7",
	}
	for n, want := range cases {
		got, ok := NewActionData(map[string]interface{}{"v": n}).GetStringOk("v")
		if !ok || got != want {
			t.Errorf("GetStringOk(%v) = %q, %v; want %q", n, got, ok, want)
		}
	}
}

// --- through the handler, on both transports ---

type bindFormState struct {
	Last string `lvt:"persist"`
}

type bindFormController struct{}

func (c *bindFormController) Mount(state bindFormState, ctx *Context) (bindFormState, error) {
	return state, nil
}

func (c *bindFormController) Add(state bindFormState, ctx *Context) (bindFormState, error) {
	var in bindInput
	if err := ctx.Bind(&in); err != nil {
		return state, err
	}
	state.Last = fmt.Sprintf("%s price=%.2f zip=%s qty=%d", in.Name, in.Price, in.Zip, in.Qty)
	return state, nil
}

func newBindFormServer(t *testing.T) *httptest.Server {
	t.Helper()
	tmpl := Must(New("bindform", WithParseText(`<div><p id="last">{{.Last}}</p>
<form method="POST" name="add">
<input name="name"><input type="number" step="0.01" name="price"><input name="zip"><input type="number" name="qty">
<button>Add</button></form></div>`)))
	srv := httptest.NewServer(tmpl.Handle(&bindFormController{}, AsState(&bindFormState{})))
	t.Cleanup(srv.Close)
	return srv
}

// The frames are the ones the client sends for a generated add form: it turns
// a value into a JSON number only when the number prints back as typed.
func TestBind_WebSocketFormFrames(t *testing.T) {
	srv := newBindFormServer(t)

	cases := []struct{ frame, want string }{
		{`{"action":"add","data":{"name":"a","price":"9.50","zip":"01234","qty":7}}`, "a price=9.50 zip=01234 qty=7"},
		{`{"action":"add","data":{"name":"b","price":29.99,"zip":90210,"qty":5}}`, "b price=29.99 zip=90210 qty=5"},
		{`{"action":"add","data":{"name":"c","price":"9.0","zip":"abc","qty":"01234"}}`, "c price=9.00 zip=abc qty=1234"},
		{`{"action":"add","data":{"name":"d","price":"1e3","zip":"1.50","qty":3}}`, "d price=1000.00 zip=1.50 qty=3"},
		{`{"action":"add","data":{"name":true,"price":"-1.20","zip":"007","qty":3}}`, "true price=-1.20 zip=007 qty=3"},
	}
	for _, tc := range cases {
		ws := connectWS(t, wsDialURL(srv, "/"))
		if err := ws.WriteMessage(websocket.TextMessage, []byte(tc.frame)); err != nil {
			t.Fatalf("ws write: %v", err)
		}
		if err := ws.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
			t.Fatalf("SetReadDeadline: %v", err)
		}
		_, reply, err := ws.ReadMessage()
		_ = ws.Close()
		if err != nil {
			t.Fatalf("read reply to %s: %v", tc.frame, err)
		}
		if !strings.Contains(string(reply), tc.want) {
			t.Errorf("sent  %s\nreply %s\nwant it to contain %q", tc.frame, reply, tc.want)
		}
	}
}

// Without JavaScript the browser posts every field as a string.
func TestBind_PlainFormPost(t *testing.T) {
	srv := newBindFormServer(t)
	client := stdlibClient(t)

	form := url.Values{"lvt-action": {"add"}, "name": {"a"}, "price": {"9.50"}, "zip": {"01234"}, "qty": {"7"}}
	resp, err := client.Post(srv.URL+"/", "application/x-www-form-urlencoded", strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	body := okBody(t, resp, "POST /")
	if want := `<p id="last">a price=9.50 zip=01234 qty=7</p>`; !strings.Contains(body, want) {
		t.Errorf("rendered body missing %s\ngot: %s", want, body)
	}
}
