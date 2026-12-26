package livetemplate

import (
	"context"
	"math"
	"testing"
)

func TestContext_GetString(t *testing.T) {
	data := map[string]interface{}{"name": "Alice"}
	ctx := NewContext(context.Background(), "test_action", data)

	if got := ctx.GetString("name"); got != "Alice" {
		t.Errorf("GetString(name) = %q, want %q", got, "Alice")
	}

	if got := ctx.GetString("missing"); got != "" {
		t.Errorf("GetString(missing) = %q, want empty", got)
	}
}

func TestContext_Action(t *testing.T) {
	ctx := NewContext(context.Background(), "increment", nil)

	if got := ctx.Action(); got != "increment" {
		t.Errorf("Action() = %q, want %q", got, "increment")
	}
}

func TestContext_UserID(t *testing.T) {
	ctx := NewContext(context.Background(), "test", nil)
	ctx = ctx.WithUserID("user-123")

	if got := ctx.UserID(); got != "user-123" {
		t.Errorf("UserID() = %q, want %q", got, "user-123")
	}
}

func TestContext_GetInt(t *testing.T) {
	data := map[string]interface{}{"count": float64(42)} // JSON numbers are float64
	ctx := NewContext(context.Background(), "test", data)

	if got := ctx.GetInt("count"); got != 42 {
		t.Errorf("GetInt(count) = %d, want 42", got)
	}

	if got := ctx.GetInt("missing"); got != 0 {
		t.Errorf("GetInt(missing) = %d, want 0", got)
	}
}

// TestContext_GetInt_NativeTypes verifies that GetInt accepts native Go
// numeric types. This matters for Session.TriggerAction, which passes
// Go-native values rather than JSON-unmarshaled ones.
func TestContext_GetInt_NativeTypes(t *testing.T) {
	data := map[string]interface{}{
		"native_int":     int(10),
		"native_int32":   int32(20),
		"native_int64":   int64(30),
		"native_uint":    uint(40),
		"native_float32": float32(50),
		"native_float64": float64(60),
		"numeric_string": "70",
	}
	ctx := NewContext(context.Background(), "test", data)

	cases := map[string]int{
		"native_int":     10,
		"native_int32":   20,
		"native_int64":   30,
		"native_uint":    40,
		"native_float32": 50,
		"native_float64": 60,
		"numeric_string": 70,
	}
	for key, want := range cases {
		if got := ctx.GetInt(key); got != want {
			t.Errorf("GetInt(%q) = %d, want %d", key, got, want)
		}
	}
}

// TestContext_GetInt_UnsignedOverflow verifies that GetInt rejects unsigned
// integers that exceed math.MaxInt on the current platform rather than
// silently wrapping to a negative value. The GetIntOk variant must return
// (0, false) for these cases so callers can detect the overflow.
func TestContext_GetInt_UnsignedOverflow(t *testing.T) {
	data := map[string]interface{}{
		"max_int":      uint64(math.MaxInt),     // exactly fits
		"overflow_u64": uint64(math.MaxInt) + 1, // one past
		// math.MaxUint is the full unsigned range on this platform — it
		// is always strictly greater than math.MaxInt regardless of word
		// size, so this case tests the uint overflow branch without
		// relying on accidental wrap-around arithmetic.
		"overflow_uint": uint(math.MaxUint),
		"int64_ok":      int64(math.MaxInt32), // fits on any platform
	}
	ctx := NewContext(context.Background(), "test", data)
	d := ctx.data

	// Exact-fit uint64: should succeed.
	if got, ok := d.GetIntOk("max_int"); !ok || got != math.MaxInt {
		t.Errorf("GetIntOk(max_int) = (%d, %v), want (%d, true)", got, ok, math.MaxInt)
	}

	// Overflowing uint64: should return (0, false), NOT a wrapped negative.
	if got, ok := d.GetIntOk("overflow_u64"); ok || got != 0 {
		t.Errorf("GetIntOk(overflow_u64) = (%d, %v), want (0, false)", got, ok)
	}

	// Overflowing uint: returns (0, false).
	if got, ok := d.GetIntOk("overflow_uint"); ok || got != 0 {
		t.Errorf("GetIntOk(overflow_uint) = (%d, %v), want (0, false)", got, ok)
	}

	// In-range int64: should succeed.
	if got, ok := d.GetIntOk("int64_ok"); !ok || got != math.MaxInt32 {
		t.Errorf("GetIntOk(int64_ok) = (%d, %v), want (%d, true)", got, ok, math.MaxInt32)
	}
}

// TestContext_GetInt_FloatRejection verifies that GetInt rejects floats
// that cannot be losslessly converted to int: NaN, ±Inf, out-of-range
// magnitudes, and non-integer values (e.g. 1.7). Silently truncating such
// values would hide caller mistakes when a float meant for a string or
// float field gets routed to GetInt.
func TestContext_GetInt_FloatRejection(t *testing.T) {
	data := map[string]interface{}{
		"integer_float64": float64(42),
		"integer_float32": float32(17),
		"nan":             math.NaN(),
		"pos_inf":         math.Inf(1),
		"neg_inf":         math.Inf(-1),
		"too_large_f64":   float64(1e20),
		"too_small_f64":   float64(-1e20),
		"non_integer_f64": float64(1.7),
		"non_integer_f32": float32(2.5),
		"max_int_as_f64":  float64(math.MaxInt32), // fits on any platform
	}
	ctx := NewContext(context.Background(), "test", data)
	d := ctx.data

	// Integer-valued floats convert cleanly.
	if got, ok := d.GetIntOk("integer_float64"); !ok || got != 42 {
		t.Errorf("GetIntOk(integer_float64) = (%d, %v), want (42, true)", got, ok)
	}
	if got, ok := d.GetIntOk("integer_float32"); !ok || got != 17 {
		t.Errorf("GetIntOk(integer_float32) = (%d, %v), want (17, true)", got, ok)
	}
	if got, ok := d.GetIntOk("max_int_as_f64"); !ok || got != math.MaxInt32 {
		t.Errorf("GetIntOk(max_int_as_f64) = (%d, %v), want (%d, true)", got, ok, math.MaxInt32)
	}

	// Non-convertible floats all return (0, false).
	rejected := []string{
		"nan",
		"pos_inf",
		"neg_inf",
		"too_large_f64",
		"too_small_f64",
		"non_integer_f64",
		"non_integer_f32",
	}
	for _, key := range rejected {
		if got, ok := d.GetIntOk(key); ok || got != 0 {
			t.Errorf("GetIntOk(%q) = (%d, %v), want (0, false)", key, got, ok)
		}
	}
}

// TestContext_GetFloat_Uint64PrecisionLoss documents the known precision
// boundary for GetFloat when reading large uint64 values. float64 has a
// 53-bit mantissa, so integer values above 2^53 cannot be represented
// exactly. This matches Go's standard float64(uint64) semantics — the
// test exists so a future refactor doesn't accidentally tighten the
// contract without also updating the doc comment in GetFloatOk.
//
// Callers that need exact large-integer round-trips should use GetInt.
func TestContext_GetFloat_Uint64PrecisionLoss(t *testing.T) {
	// 2^53 is the largest integer exactly representable in float64.
	// 2^53 + 1 cannot be represented — it rounds to 2^53.
	const exact = uint64(1 << 53)
	const beyond = uint64(1<<53) + 1

	data := map[string]interface{}{
		"exact":  exact,
		"beyond": beyond,
	}
	ctx := NewContext(context.Background(), "test", data)
	d := ctx.data

	// The 2^53 boundary converts exactly.
	if got, ok := d.GetFloatOk("exact"); !ok || got != float64(exact) {
		t.Errorf("GetFloatOk(exact) = (%v, %v), want (%v, true)", got, ok, float64(exact))
	}

	// Beyond 2^53: the uint64 value cannot be represented exactly in
	// float64. GetFloatOk still returns (value, true) — the rounded
	// float — and the contract is that the caller knows they're
	// reading a float, not a lossless integer.
	got, ok := d.GetFloatOk("beyond")
	if !ok {
		t.Fatalf("GetFloatOk(beyond) unexpectedly returned ok=false")
	}

	// Demonstrate the precision loss by round-tripping through uint64.
	// The float64 approximation of (2^53 + 1) rounds to (2^53), so
	// converting back to uint64 gives 2^53, not the original 2^53+1.
	// A comparison like `got == float64(beyond)` does NOT demonstrate
	// precision loss — the compiler evaluates float64(beyond) at
	// compile time and produces the same rounded value, so the
	// equality is trivially true. Round-tripping through uint64 is
	// the only way to observe that the exact integer identity was
	// lost during conversion.
	recovered := uint64(got)
	if recovered == beyond {
		t.Errorf("Expected precision loss at 2^53+1, but round-trip uint64(float64(%d)) == %d (no loss observed)", beyond, recovered)
	}
	if recovered != exact {
		t.Errorf("Expected round-trip to round down to 2^53 (%d), got %d", exact, recovered)
	}
}

// TestContext_GetFloat_NativeTypes mirrors TestContext_GetInt_NativeTypes
// for the float path. Verifies that all Go numeric types convert cleanly
// to float64 via GetFloat.
func TestContext_GetFloat_NativeTypes(t *testing.T) {
	data := map[string]interface{}{
		"native_int":     int(10),
		"native_int32":   int32(20),
		"native_int64":   int64(30),
		"native_uint":    uint(40),
		"native_uint32":  uint32(45),
		"native_float32": float32(50.5),
		"native_float64": float64(60.25),
		"numeric_string": "70.5",
	}
	ctx := NewContext(context.Background(), "test", data)

	cases := map[string]float64{
		"native_int":     10,
		"native_int32":   20,
		"native_int64":   30,
		"native_uint":    40,
		"native_uint32":  45,
		"native_float32": 50.5,
		"native_float64": 60.25,
		"numeric_string": 70.5,
	}
	for key, want := range cases {
		if got := ctx.GetFloat(key); got != want {
			t.Errorf("GetFloat(%q) = %v, want %v", key, got, want)
		}
	}
}

func TestContext_GetBool(t *testing.T) {
	data := map[string]interface{}{"active": true}
	ctx := NewContext(context.Background(), "test", data)

	if got := ctx.GetBool("active"); !got {
		t.Error("GetBool(active) = false, want true")
	}

	if got := ctx.GetBool("missing"); got {
		t.Error("GetBool(missing) = true, want false")
	}
}

func TestContext_GetBool_StringValues(t *testing.T) {
	// HTTP form submissions send booleans as strings "true"/"false"
	// GetBool should handle both boolean and string representations
	data := map[string]interface{}{
		"bool_true":  true,
		"bool_false": false,
		"str_true":   "true",
		"str_false":  "false",
		"str_value":  "yes",
		"str_empty":  "",
	}
	ctx := NewContext(context.Background(), "test", data)

	// Boolean values should work
	if got := ctx.GetBool("bool_true"); !got {
		t.Error("GetBool(bool_true) = false, want true")
	}
	if got := ctx.GetBool("bool_false"); got {
		t.Error("GetBool(bool_false) = true, want false")
	}

	// String "true"/"false" should work (HTTP form path)
	if got := ctx.GetBool("str_true"); !got {
		t.Error("GetBool(str_true) = false, want true")
	}
	if got := ctx.GetBool("str_false"); got {
		t.Error("GetBool(str_false) = true, want false")
	}

	// Any other text is the value of a ticked checkbox
	if got := ctx.GetBool("str_value"); !got {
		t.Error("GetBool(str_value) = false, want true")
	}
	if got := ctx.GetBool("str_empty"); got {
		t.Error("GetBool(str_empty) = true, want false")
	}
}

func TestContext_Has(t *testing.T) {
	data := map[string]interface{}{"exists": "value"}
	ctx := NewContext(context.Background(), "test", data)

	if !ctx.Has("exists") {
		t.Error("Has(exists) = false, want true")
	}

	if ctx.Has("missing") {
		t.Error("Has(missing) = true, want false")
	}
}

func TestContext_WithSession(t *testing.T) {
	ctx := NewContext(context.Background(), "test", nil)

	// Session should be nil initially
	if ctx.Session() != nil {
		t.Error("Session() should be nil initially")
	}

	// After WithSession, should have session
	// Note: We use nil as Session interface for this test since we're just testing the setter
	// A full test would need a mock Session implementation
}

type testContextKey string

func TestContext_StandardContext(t *testing.T) {
	baseCtx := context.WithValue(context.Background(), testContextKey("key"), "value")
	ctx := NewContext(baseCtx, "test", nil)

	// Should be able to use Context methods
	if ctx.Value(testContextKey("key")) != "value" {
		t.Error("Context.Value should work via embedded context.Context")
	}
}

func TestContext_NilData(t *testing.T) {
	ctx := NewContext(context.Background(), "test", nil)

	// Should not panic on nil data
	if got := ctx.GetString("any"); got != "" {
		t.Errorf("GetString with nil data = %q, want empty", got)
	}

	if got := ctx.GetInt("any"); got != 0 {
		t.Errorf("GetInt with nil data = %d, want 0", got)
	}

	if ctx.Has("any") {
		t.Error("Has with nil data = true, want false")
	}
}

func TestContext_GetString_NumericValues(t *testing.T) {
	// The client-side parseValue() converts numeric strings like "1" to numbers.
	// GetString should handle both string and numeric values.
	data := map[string]interface{}{
		"id_string": "123",
		"id_int":    float64(456), // JSON numbers are float64
		"id_float":  float64(3.14),
		"negative":  float64(-42),
		"safe_int":  float64(9007199254740991), // Max safe integer in JavaScript
		"zero":      float64(0),
	}
	ctx := NewContext(context.Background(), "test", data)

	// String value should work as before
	if got := ctx.GetString("id_string"); got != "123" {
		t.Errorf("GetString(id_string) = %q, want %q", got, "123")
	}

	// Integer as float64 should convert to string
	if got := ctx.GetString("id_int"); got != "456" {
		t.Errorf("GetString(id_int) = %q, want %q", got, "456")
	}

	// Float should convert to string without scientific notation
	if got := ctx.GetString("id_float"); got != "3.14" {
		t.Errorf("GetString(id_float) = %q, want %q", got, "3.14")
	}

	// Negative integers should work
	if got := ctx.GetString("negative"); got != "-42" {
		t.Errorf("GetString(negative) = %q, want %q", got, "-42")
	}

	// Large integers within safe range should work
	if got := ctx.GetString("safe_int"); got != "9007199254740991" {
		t.Errorf("GetString(safe_int) = %q, want %q", got, "9007199254740991")
	}

	// Zero should work
	if got := ctx.GetString("zero"); got != "0" {
		t.Errorf("GetString(zero) = %q, want %q", got, "0")
	}
}

// TestContext_ConnectKindHelpers exhaustively verifies the IsInitialMount /
// IsNewConnect / IsReconnect matrix across every ConnectKind value, including
// the default (zero-value) case where WithConnectKind was never called. The
// helpers must be mutually exclusive — at most one can be true for any
// given Context.
func TestContext_ConnectKindHelpers(t *testing.T) {
	tests := []struct {
		name           string
		set            bool // false => leave ConnectKind defaulted (zero-value path)
		kind           ConnectKind
		wantInitialMnt bool
		wantNewConnect bool
		wantReconnect  bool
	}{
		{name: "default (no WithConnectKind)", set: false, wantInitialMnt: false, wantNewConnect: false, wantReconnect: false},
		{name: "ConnectKindAction", set: true, kind: ConnectKindAction, wantInitialMnt: false, wantNewConnect: false, wantReconnect: false},
		{name: "ConnectKindInitialMount", set: true, kind: ConnectKindInitialMount, wantInitialMnt: true, wantNewConnect: false, wantReconnect: false},
		{name: "ConnectKindNewConnect", set: true, kind: ConnectKindNewConnect, wantInitialMnt: false, wantNewConnect: true, wantReconnect: false},
		{name: "ConnectKindReconnect", set: true, kind: ConnectKindReconnect, wantInitialMnt: false, wantNewConnect: false, wantReconnect: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := NewContext(context.Background(), "", nil)
			if tc.set {
				ctx = ctx.WithConnectKind(tc.kind)
			}
			if got := ctx.IsInitialMount(); got != tc.wantInitialMnt {
				t.Errorf("IsInitialMount() = %v, want %v", got, tc.wantInitialMnt)
			}
			if got := ctx.IsNewConnect(); got != tc.wantNewConnect {
				t.Errorf("IsNewConnect() = %v, want %v", got, tc.wantNewConnect)
			}
			if got := ctx.IsReconnect(); got != tc.wantReconnect {
				t.Errorf("IsReconnect() = %v, want %v", got, tc.wantReconnect)
			}
			// Mutual exclusion: at most one helper may be true at a time.
			trueCount := 0
			for _, b := range []bool{tc.wantInitialMnt, tc.wantNewConnect, tc.wantReconnect} {
				if b {
					trueCount++
				}
			}
			if trueCount > 1 {
				t.Errorf("test case advertises %d true helpers — they must be mutually exclusive", trueCount)
			}
		})
	}
}

// TestConnectKind_String verifies the Stringer produces stable, human-readable
// names for every defined value plus a safe fallback for unknown values
// (future variants must not panic existing log scrapers).
func TestConnectKind_String(t *testing.T) {
	cases := map[ConnectKind]string{
		ConnectKindAction:       "action",
		ConnectKindInitialMount: "initial_mount",
		ConnectKindNewConnect:   "new_connect",
		ConnectKindReconnect:    "reconnect",
		ConnectKind(99):         "ConnectKind(99)", // unknown future value
	}
	for k, want := range cases {
		if got := k.String(); got != want {
			t.Errorf("ConnectKind(%d).String() = %q, want %q", int(k), got, want)
		}
	}
}

// TestContext_WithConnectKindIsImmutable verifies WithConnectKind follows the
// same copy-on-write pattern as WithAction/WithUserID — the receiver is
// untouched and a new Context is returned.
func TestContext_WithConnectKindIsImmutable(t *testing.T) {
	parent := NewContext(context.Background(), "", nil)
	child := parent.WithConnectKind(ConnectKindReconnect)

	if parent.IsReconnect() {
		t.Error("parent Context mutated by WithConnectKind, want it untouched")
	}
	if !child.IsReconnect() {
		t.Error("child Context did not record ConnectKindReconnect")
	}
}
