package livetemplate

import (
	"cmp"
	"encoding"
	"encoding/json"
	"math"
	"reflect"
	"strconv"
	"strings"
)

var (
	jsonUnmarshalerType = reflect.TypeOf((*json.Unmarshaler)(nil)).Elem()
	textUnmarshalerType = reflect.TypeOf((*encoding.TextUnmarshaler)(nil)).Elem()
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
			out := make(map[string]interface{}, len(m))
			for k, mv := range m {
				out[k] = mv
			}
			coerceStructFields(out, t)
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
		// A plain form sends one tick of a list of checkboxes as one text. The
		// decoder reads the text of a []byte as base64.
		if s, ok := v.(string); ok && t.Elem().Kind() != reflect.Uint8 {
			v = []interface{}{s}
		}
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

// coerceField is coerceForBind for a field of a form. The client sends false for a
// checkbox without a tick, and a plain form leaves it out. So false gives the zero
// value here, and in a list it stays a value.
func coerceField(v interface{}, t reflect.Type) (interface{}, bool) {
	elem := t
	for elem.Kind() == reflect.Pointer {
		elem = elem.Elem()
	}
	if v != false || decodesItself(elem) {
		return coerceForBind(v, t)
	}
	switch elem.Kind() {
	case reflect.Bool, reflect.Interface, reflect.Struct, reflect.Map:
		return v, true
	case reflect.Slice, reflect.Array:
		return nil, true
	}
	if t != elem {
		return nil, true
	}
	if elem.Kind() == reflect.String {
		return "", true
	}
	return 0, true
}

// decodesItself reports whether t knows by itself what it accepts.
func decodesItself(t reflect.Type) bool {
	pt := reflect.PointerTo(t)
	return pt.Implements(jsonUnmarshalerType) || pt.Implements(textUnmarshalerType)
}

// coerceStructFields converts, in place, the entries of m that decode into
// the fields of struct type t. Keys match the way the decoder matches them:
// by json tag or field name, exact case first.
func coerceStructFields(m map[string]interface{}, t reflect.Type) {
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag := f.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name, opts, _ := strings.Cut(tag, ",")

		if f.Anonymous && name == "" {
			ft := f.Type
			for ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			if ft.Kind() == reflect.Struct {
				coerceStructFields(m, ft)
				continue
			}
		}
		// A ",string" field wants its number quoted; leave that to the decoder.
		if !f.IsExported() || hasTagOption(opts, "string") {
			continue
		}
		if name == "" {
			name = f.Name
		}

		key, ok := findKey(m, name)
		if !ok {
			continue
		}
		if cv, keep := coerceField(m[key], f.Type); keep {
			m[key] = cv
		} else {
			delete(m, key)
		}
	}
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

func findKey(m map[string]interface{}, name string) (string, bool) {
	if _, ok := m[name]; ok {
		return name, true
	}
	for k := range m {
		if strings.EqualFold(k, name) {
			return k, true
		}
	}
	return "", false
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
