package livetemplate

import (
	"cmp"
	"encoding"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/livetemplate/livetemplate/internal/jsonutil"
)

var (
	jsonUnmarshalerType = reflect.TypeOf((*json.Unmarshaler)(nil)).Elem()
	textUnmarshalerType = reflect.TypeOf((*encoding.TextUnmarshaler)(nil)).Elem()
	byteType            = reflect.TypeOf(byte(0))
)

// coerceForBind returns a copy of v reshaped so it decodes into a value of
// type t. Action data reaches Bind untyped: the value of a form field is the
// text that the user typed, but a checkbox is a bool or a list, and for a button or
// a data-* attribute the client guesses a type from the text alone. Only the destination type can settle it,
// so the scalar is converted here, where that type is known.
//
// The second result is false when the value should be left out altogether: an
// empty string bound to a number is an empty form control, not a malformed one.
//
// A value that cannot be converted is returned unchanged, and the decoder
// reports it as it always has.
func coerceForBind(v interface{}, t reflect.Type) (interface{}, bool) {
	optional := t.Kind() == reflect.Pointer
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if decodesItself(t) {
		return v, true
	}

	switch t.Kind() {
	case reflect.String:
		if s, ok := scalarToString(v); ok {
			return s, true
		}
	case reflect.Bool:
		switch x := v.(type) {
		case string:
			b, ok := parseFormBool(x)
			return b, ok || !optional // an empty text leaves a pointer nil
		case float64:
			if !math.IsNaN(x) {
				return x != 0, true
			}
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if s, ok := v.(string); ok {
			if s = wholeNumber(s); s == "" {
				return nil, false
			}
			if n, err := strconv.ParseInt(s, 10, t.Bits()); err == nil {
				return n, true
			}
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		if s, ok := v.(string); ok {
			if s = wholeNumber(s); s == "" {
				return nil, false
			}
			if n, err := strconv.ParseUint(s, 10, t.Bits()); err == nil {
				return n, true
			}
		}
	case reflect.Float32, reflect.Float64:
		if s, ok := v.(string); ok {
			if strings.TrimSpace(s) == "" {
				return nil, false
			}
			if f, ok := parseDecimal(s, t.Bits()); ok {
				return f, true
			}
		}
	case reflect.Struct:
		if m, ok := v.(map[string]interface{}); ok {
			fields := bindFieldsOf(t)
			out := make(map[string]interface{}, len(m))
			for k, mv := range m {
				if cv, keep := fields.coerce(k, mv); keep {
					out[k] = cv
				}
			}
			return out, true
		}
	case reflect.Map:
		if m, ok := v.(map[string]interface{}); ok {
			out := make(map[string]interface{}, len(m))
			for k, mv := range m {
				if cv, keep := coerceField(mv, t.Elem()); keep {
					out[k] = cv
				}
			}
			return out, true
		}
	case reflect.Slice, reflect.Array:
		if s, ok := v.([]interface{}); ok {
			out := make([]interface{}, len(s))
			for i, sv := range s {
				// An element cannot be left out without shifting the rest, so
				// an empty one stays and the decoder rejects it.
				if cv, keep := coerceForBind(sv, t.Elem()); keep {
					out[i] = cv
				} else {
					out[i] = sv
				}
			}
			return out, true
		}
	}
	return v, true
}

// coerceField is coerceForBind for a field of a form. A plain form sends one tick
// of several checkboxes as one text, so a text gives a list of one here. The client
// sends false for a checkbox without a tick, and a plain form leaves it out, so
// false gives the zero value. Inside a list, a text and false stay a value.
func coerceField(v interface{}, t reflect.Type) (interface{}, bool) {
	elem := t
	for elem.Kind() == reflect.Pointer {
		elem = elem.Elem()
	}
	if list, ok := v.([]interface{}); ok && !readsList(elem, list) {
		if v, ok = lastOf(list); !ok {
			if decodesItself(elem) {
				return nil, false
			}
			v = "" // without a choice, it is an empty field
		}
	}
	if s, ok := v.(string); ok && isTextList(elem) {
		v = []interface{}{s}
	}
	if v != false || reflect.PointerTo(elem).Implements(jsonUnmarshalerType) {
		return coerceForBind(v, t)
	}
	optional := t != elem
	switch kind := elem.Kind(); {
	case decodesItself(elem):
		return nil, optional // UnmarshalText reads no false
	case kind == reflect.Bool, kind == reflect.Interface, kind == reflect.Struct, kind == reflect.Map:
		return v, true
	case optional, kind == reflect.Slice, kind == reflect.Array:
		return nil, true
	case kind == reflect.String:
		return "", true
	}
	return 0, true
}

// lastOf returns the last value of a list, or false if there is none. Fields with one
// name, and a select with multiple, arrive as a list. A type for one value takes the last.
func lastOf(list []interface{}) (interface{}, bool) {
	if len(list) == 0 {
		return nil, false
	}
	return list[len(list)-1], true
}

// readsList reports whether a value of type t holds the list itself. Only a type with
// its own UnmarshalJSON must be asked.
func readsList(t reflect.Type, list []interface{}) bool {
	if pt := reflect.PointerTo(t); pt.Implements(jsonUnmarshalerType) {
		b, err := jsonutil.API.Marshal(list)
		return err == nil && reflect.New(t).Interface().(json.Unmarshaler).UnmarshalJSON(b) == nil
	} else if pt.Implements(textUnmarshalerType) {
		return false
	}
	switch t.Kind() {
	case reflect.Slice, reflect.Array:
		last, _ := lastOf(list)
		_, isText := last.(string)
		return t.Elem() != byteType || !isText
	case reflect.Interface, reflect.Map, reflect.Struct:
		return true
	}
	return false
}

// isTextList reports whether t is a list that reads no text by itself. The decoder
// reads a text for a []byte as base64.
func isTextList(t reflect.Type) bool {
	return (t.Kind() == reflect.Slice || t.Kind() == reflect.Array) && t.Elem() != byteType && !decodesItself(t)
}

// decodesItself reports whether t knows by itself what it accepts.
func decodesItself(t reflect.Type) bool {
	pt := reflect.PointerTo(t)
	return pt.Implements(jsonUnmarshalerType) || pt.Implements(textUnmarshalerType)
}

// bindField is the field of a struct that the decoder fills for a key.
type bindField struct {
	typ    reflect.Type
	quoted bool // the option ",string" of the json tag
	tagged bool
	depth  int // the number of embedded structs around the field
}

// bindFields has the field for each key, also for the key in lower case.
type bindFields map[string]bindField

var bindFieldCache sync.Map // reflect.Type to bindFields

func bindFieldsOf(t reflect.Type) bindFields {
	if fields, ok := bindFieldCache.Load(t); ok {
		return fields.(bindFields)
	}
	exact := bindFields{}
	exact.add(t, 0)
	fields := maps.Clone(exact)
	for name, f := range exact {
		if _, ok := fields[strings.ToLower(name)]; !ok {
			fields[strings.ToLower(name)] = f
		}
	}
	bindFieldCache.Store(t, fields)
	return fields
}

// add adds the fields of struct type t. If two fields have one name, the decoder
// fills the one with fewer structs around it, and neither one at the same depth. If
// only one of them has a json tag, it fills the later one.
func (fields bindFields) add(t reflect.Type, depth int) {
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag := f.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name, opts, _ := strings.Cut(tag, ",")
		if f.Anonymous && name == "" {
			ft := f.Type
			if ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			if ft.Kind() == reflect.Struct {
				fields.add(ft, depth+1)
				continue
			}
		}
		if !f.IsExported() {
			continue
		}
		name = cmp.Or(name, f.Name)
		added := bindField{f.Type, hasTagOption(opts, "string"), tag != "", depth}
		if old, ok := fields[name]; ok && old.tagged == added.tagged && old.depth <= depth {
			if old.depth == depth {
				delete(fields, name)
			}
			continue
		}
		fields[name] = added
	}
}

// boundKeys returns the keys of m that Bind gives to a value of type t.
func boundKeys(m map[string]interface{}, t reflect.Type) []string {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if pt := reflect.PointerTo(t); t.Kind() != reflect.Struct || pt.Implements(jsonUnmarshalerType) {
		return slices.Sorted(maps.Keys(m))
	}
	fields := bindFieldsOf(t)
	var keys []string
	for key := range m {
		if _, ok := fields.of(key); ok {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	return keys
}

// of returns the field that the decoder fills for key.
func (fields bindFields) of(key string) (bindField, bool) {
	f, ok := fields[key]
	if !ok {
		f, ok = fields[strings.ToLower(key)]
	}
	return f, ok
}

// coerce converts the value v of key for the field that the decoder fills.
func (fields bindFields) coerce(key string, v interface{}) (interface{}, bool) {
	f, ok := fields.of(key)
	if !ok {
		return v, true
	}
	if !f.quoted {
		return coerceField(v, f.typ)
	}
	if list, ok := v.([]interface{}); ok {
		if v, ok = lastOf(list); !ok {
			return nil, false
		}
	}
	// The decoder wants a quoted value, so only the bool of a checkbox needs quotes.
	if _, ok := v.(bool); !ok {
		return v, true
	}
	cv, keep := coerceField(v, f.typ)
	if keep && cv != nil {
		cv = fmt.Sprintf("%#v", cv)
	}
	return cv, keep
}

func hasTagOption(opts, want string) bool {
	for opts != "" {
		var opt string
		opt, opts, _ = strings.Cut(opts, ",")
		if opt == want {
			return true
		}
	}
	return false
}

// scalarToString returns the text of a bool or number that stands where a
// string was expected.
func scalarToString(v interface{}) (string, bool) {
	switch x := v.(type) {
	case bool:
		return strconv.FormatBool(x), true
	case float64:
		return formatNumber(x), true
	case float32:
		return formatNumber(float64(x)), true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(rv.Int(), 10), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return strconv.FormatUint(rv.Uint(), 10), true
	}
	return "", false
}

// formatNumber formats f the way JavaScript's Number.prototype.toString does.
// The client turns the text of a button or a data-* attribute into a number only
// when that formatting gives the text back, so this recovers the text.
func formatNumber(f float64) string {
	format := byte('f')
	if abs := math.Abs(f); abs != 0 && (abs < 1e-6 || abs >= 1e21) {
		format = 'e'
	}
	b := strconv.AppendFloat(nil, f, format, -1, 64)
	if format == 'e' {
		// Go pads the exponent to two digits (1e-07); JavaScript does not.
		if n := len(b); n >= 4 && b[n-4] == 'e' && b[n-2] == '0' {
			b[n-2] = b[n-1]
			b = b[:n-1]
		}
	}
	return string(b)
}

// parseDecimal parses a finite decimal number, also with spaces around it.
// strconv.ParseFloat alone also accepts hex floats, digit separators, "inf" and
// "nan", none of which a form field means as a number.
func parseDecimal(s string, bits int) (float64, bool) {
	if strings.ContainsAny(s, "xXpP_") {
		return 0, false
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(s), bits)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	return f, true
}

// wholeNumber removes the spaces around s, and writes a whole number such as 1e3
// or 10.0 with digits only. It works on the text, because a float64 rounds.
func wholeNumber(s string) string {
	s = strings.TrimSpace(s)
	if !strings.ContainsAny(s, ".eE") {
		return s
	}
	if _, ok := parseDecimal(s, 64); !ok {
		return s
	}
	mantissa, exponent, _ := strings.Cut(strings.ToLower(s), "e")
	number := strings.TrimLeft(mantissa, "+-")
	sign := mantissa[:len(mantissa)-len(number)]
	whole, fraction, _ := strings.Cut(number, ".")
	digits := strings.TrimRight(whole+fraction, "0")
	if digits == "" {
		return sign + "0"
	}
	shift, err := strconv.Atoi(cmp.Or(exponent, "0"))
	zeros := len(whole) + shift - len(digits)
	if err != nil || zeros < 0 {
		return s
	}
	return sign + digits + strings.Repeat("0", zeros)
}

// parseFormBool reads the text of a form field as a bool. ok is false for an empty
// text. The value of a ticked checkbox can be any text, so each other one is true.
func parseFormBool(s string) (value, ok bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "":
		return false, false
	case "false", "0", "off", "no":
		return false, true
	}
	return true, true
}
