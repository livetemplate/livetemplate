package livetemplate

import (
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"net/http"
	"net/url"
	"path"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"github.com/go-playground/validator/v10"
	"github.com/livetemplate/livetemplate/internal/jsonutil"
	"github.com/livetemplate/livetemplate/internal/send"
)

// HTTP context errors for Context methods
var (
	// ErrNoHTTPContext is returned when a method that needs an HTTP response, such as
	// SetCookie or SignIn, is called without one, as in a WebSocket action. To set a
	// cookie, send the form over HTTP (lvt-form:no-intercept). A login cookie should be
	// HttpOnly, and only an HTTP response can set such a cookie.
	//
	// Redirect needs no HTTP response. It returns this error only in the Mount before an
	// action over HTTP, see Context.Redirect.
	ErrNoHTTPContext = errors.New("HTTP methods require HTTP context (not available in WebSocket actions)")

	// ErrNotFound, returned from Mount on a page load (wrapped or not),
	// makes the page answer 404 instead of 500. From Mount of a page with
	// a WebSocket, or from the result of its work, the browser loads the
	// page again. Elsewhere it is an error like any other.
	ErrNotFound = errors.New("not found")

	// ErrInvalidRedirectCode is returned when Redirect is called with a non-3xx status code.
	ErrInvalidRedirectCode = errors.New("invalid redirect status code (must be 3xx)")

	// ErrInvalidRedirectURL is returned when Redirect is called with a potentially
	// unsafe URL that could lead to open redirect vulnerabilities.
	ErrInvalidRedirectURL = errors.New("invalid redirect URL (must be a path or relative reference with no scheme or host)")
)

// message is an alias for internal/send.ActionMessage for backward compatibility
type message = send.ActionMessage

// defaultFormAction is the action of a form post that names none: no name of the form
// or of the button. The client sends it too.
// Maps to the Submit() method on the controller via methodNameToActions().
const defaultFormAction = "submit"

// actionNavigate is a reserved WebSocket-only action name. The event loop
// re-runs Mount with msg.Data as query params instead of routing through
// DispatchWithState, so no controller method named "__navigate__" is required.
const actionNavigate = "__navigate__"

// actionRemount is a reserved server-side action name. A connection that
// receives it from a topic or Session.TriggerAction re-runs Mount instead of
// routing through DispatchWithState. LiveHandler.Remount publishes it.
const actionRemount = "__remount__"

// actionSync is a reserved server-side action name. A connection that
// receives it takes the session's stored lvt:"persist,sync" fields, keeps its
// other fields and re-runs Mount. The handler sends it to a session's other
// tabs when an action changed a sync field; an app cannot send it.
const actionSync = "__sync__"

// actionLeft is a reserved server-side action name. A connection that receives it takes over
// what a form with a file changed on an older connection of the same page.
const actionLeft = "__left__"

// actionClose is a reserved server-side action name that LiveHandler.Close
// sends to other instances. handleTopicActionMessage closes the topic's
// connections for it directly, with the reason in data["reason"]; it never
// goes through a connection's dispatch queue.
const actionClose = "__close__"

// actionChanged is a reserved server-side action name. Changed sends it to a page whose
// Mount read what changed, and the page then runs Mount as for a Remount.
const actionChanged = "__changed__"

// actionEndSession is a reserved server-side action name. Context.EndSession sends it to the
// other servers, which close the tabs of the session. See closeEnded.
const actionEndSession = "__end_session__"

// actionPing is a reserved WebSocket-only action name for the client liveness
// heartbeat. The reader replies with a tiny pong, also while an action runs. Only
// a ping of more than maxPing bytes gets to the event loop. The ping exists so a
// client can detect a dead/zombie socket (one that still reports OPEN but whose TCP
// is gone, a documented mobile behaviour) by the ABSENCE of a pong within its
// timeout, and reconnect. No controller method named "__ping__" is required.
const actionPing = "__ping__"

// warnOfWire writes a warning when the client in a browser reads another message
// format than this server writes. Each ping has the number of the client. A client
// before format 4 sends none.
func warnOfWire(client any) {
	n, ok := client.(float64)
	if ok && n == send.Wire {
		return
	}
	reads := "3 or older"
	if ok {
		reads = strconv.FormatFloat(n, 'g', -1, 64)
	}
	slog.Warn("The client in a browser reads another message format than this server writes, so a page can stay wrong. "+
		"Use the version of @livetemplate/client that belongs to this version of livetemplate",
		slog.String("component", "live_handler"),
		slog.String("client_format", reads),
		slog.Int("server_format", send.Wire))
}

// actionFull is a reserved WebSocket-only action name. A client sends it when it
// could not do an update, so its page is wrong. The event loop forgets what the
// browser shows and answers with the full page. The state, the errors of the
// fields and the running Async calls stay. Over HTTP a GET for JSON does the same.
const actionFull = "__full__"

// applyFormAction finds the action of a form post: the clicked button if
// resolveSubmitButton can tell it, else defaultFormAction.
func (h *liveHandler) applyFormAction(msg *message, state interface{}) {
	if msg.Guessed && h.config.Template.controls.isInput(msg.Action) && !HasActionMethod(h.config.Controller, state, msg.Action) {
		// The parser took an empty input for the button.
		msg.Data[msg.Action] = ""
		msg.Action, msg.Submitter = "", ""
	}
	h.resolveSubmitButton(msg, state)
	if msg.Action == "" {
		msg.Action = defaultFormAction
	}
}

// resolveSubmitButton finds the clicked button of a form post that the
// parser could not route. A button with name="X" arrives as "X=", so when an
// input of the form is also empty, the parser sees two candidates and sets
// no action. Of the empty fields, the one that names an action of the
// controller is the button. It changes nothing when none or several do. An
// empty input named like an action, in a form whose button has no name, is
// taken as the button too, where the post used to fall back to Submit.
func (h *liveHandler) resolveSubmitButton(msg *message, state interface{}) {
	if msg.Action != "" || state == nil {
		return
	}
	var button string
	for key, v := range msg.Data {
		// "action" is never a button, as in the parser's detectSubmitButtonName,
		// and neither is a capability action, which the client sends itself.
		if s, ok := v.(string); !ok || s != "" || key == "action" {
			continue
		}
		if k := canonicalActionKey(key); k == CapabilityChange || k == CapabilityValidate {
			continue
		}
		if !HasActionMethod(h.config.Controller, state, key) {
			continue
		}
		if button != "" {
			return // a second match: ambiguous, whatever the map order
		}
		button = key
	}
	if button == "" {
		return
	}
	msg.Action, msg.Submitter = button, button
	delete(msg.Data, button)
}

// ActionData wraps action data with utilities for binding and validation
type ActionData struct {
	raw   map[string]interface{}
	reads *readFields // nil if nobody asks
}

// readFields has the names of the fields whose value the app read. Work of the app
// in a goroutine can read them too.
type readFields struct {
	mu    sync.Mutex
	names []string
}

// take returns the names, in the sequence of the first read.
func (r *readFields) take() []string {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	names := r.names
	r.names = nil
	if names == nil {
		return []string{} // an answer too: the app read no field
	}
	return names
}

// noteReads starts to note which fields the app reads.
func (a *ActionData) noteReads() *readFields {
	a.reads = new(readFields)
	return a.reads
}

// value returns the value of a field for the app.
func (a *ActionData) value(key string) interface{} {
	v, ok := a.raw[key]
	if ok && a.reads != nil {
		a.read(key)
	}
	return v
}

// one is value for a field of which the app wants one value.
func (a *ActionData) one(key string) interface{} {
	v := a.value(key)
	if list, ok := v.([]interface{}); ok {
		v, _ = lastOf(list)
	}
	return v
}

func (a *ActionData) read(keys ...string) {
	a.reads.mu.Lock()
	defer a.reads.mu.Unlock()
	for _, key := range keys {
		if !slices.Contains(a.reads.names, key) {
			a.reads.names = append(a.reads.names, key)
		}
	}
}

// newActionData creates ActionData from a map (internal use only)
func newActionData(data map[string]interface{}) *ActionData {
	return &ActionData{raw: data}
}

// NewActionData creates ActionData from a map
// This is the public version for use by external packages like livepage
func NewActionData(data map[string]interface{}) *ActionData {
	return newActionData(data)
}

// Bind unmarshals the data into a struct.
//
// A scalar is converted to the type of the field it lands in. The value of a
// form field is the text that the user typed, with its spaces. Over the WebSocket, a
// checkbox is a bool, and several with the same name are a list. The value of a
// button or a data-* attribute is a number or a bool when its text looks like one.
//
//   - A string into a number field is parsed as a decimal, without the spaces
//     around it: "9.50" is 9.5, and "01234" and "1e3" into an int are 1234 and
//     1000.
//   - A number or bool into a string field becomes its text: 90210 is "90210".
//     A string is never touched, so "01234" keeps its zero.
//   - A string or number into a bool field follows GetBoolOk. An empty string is
//     false, and a pointer stays nil.
//   - An empty string into a number field counts as absent: the field keeps its
//     value, and a pointer stays nil.
//   - A string into a list gives a list of one, because a plain form sends one tick
//     of several checkboxes as one string. This is for a field or a map entry, and
//     not for a list inside a list. A []byte still reads base64.
//   - false into a string, a number or a list gives the zero value. The client
//     sends it for a checkbox without a tick, and a plain form sends nothing.
//   - A list into a field for one value gives the last value of the list, and an empty
//     list counts as absent. Two fields with one name send a list, for example a slider
//     with a number field beside it. A type with UnmarshalJSON gets the full list if
//     it reads lists.
//
// A value that fits none of these is left for the decoder to reject. A field
// whose type implements json.Unmarshaler or encoding.TextUnmarshaler receives
// the value as sent. Only false counts as absent for a type without UnmarshalJSON.
func (a *ActionData) Bind(v interface{}) error {
	var data interface{} = a.raw
	if t := reflect.TypeOf(v); t != nil {
		data, _ = coerceForBind(data, t)
		if a.reads != nil {
			a.read(boundKeys(a.raw, t)...)
		}
	}
	b, err := jsonutil.API.Marshal(data)
	if err != nil {
		return fmt.Errorf("failed to marshal data: %w", err)
	}
	return jsonutil.API.Unmarshal(b, v)
}

// BindAndValidate binds data to struct and validates it in one step. A text of
// only spaces does not satisfy a required tag, and v still gets it as typed.
func (a *ActionData) BindAndValidate(v interface{}, validate *validator.Validate) error {
	// The errors of v when each text of only spaces is empty. The next Bind writes
	// the same fields as typed.
	var blank validator.ValidationErrors
	if data, found := withoutBlanks(a.raw); found && newActionData(data.(map[string]interface{})).Bind(v) == nil {
		blank, _ = validate.Struct(v).(validator.ValidationErrors)
	}
	if err := a.Bind(v); err != nil {
		return err
	}

	err := validate.Struct(v)
	if len(blank) > 0 {
		typed, _ := err.(validator.ValidationErrors)
		if errs := addMissing(typed, blank, reflect.TypeOf(v).Elem()); len(errs) > 0 {
			err = errs
		}
	}
	if err != nil {
		return ValidationToMultiError(err)
	}

	return nil
}

// addMissing returns the errors of a struct of type t: typed are those of the data as
// typed, and blank those with each text of only spaces empty. A required field
// that is empty in blank replaces its error in typed.
func addMissing(typed, blank validator.ValidationErrors, t reflect.Type) (errs validator.ValidationErrors) {
	has := func(errs validator.ValidationErrors, e validator.FieldError) bool {
		return slices.ContainsFunc(errs, func(o validator.FieldError) bool { return o.Namespace() == e.Namespace() })
	}
	for _, e := range blank {
		if strings.HasPrefix(e.ActualTag(), "required") {
			errs = append(errs, e)
		} else if !has(typed, e) && isRequired(t, e) {
			errs = append(errs, missingError{e})
		}
	}
	for _, e := range typed {
		if !has(errs, e) {
			errs = append(errs, e)
		}
	}
	return errs
}

// missingError is the error of a rule before required, for a text of only spaces.
type missingError struct{ validator.FieldError }

func (missingError) Tag() string { return "required" }

var namespaceIndex = regexp.MustCompile(`\[[^\]]*\]`)

// isRequired reports whether the field of e has the rule required. The validator
// reports only the first rule that fails, so the tag of the field must say it.
func isRequired(t reflect.Type, e validator.FieldError) bool {
	path := strings.TrimPrefix(e.StructNamespace(), t.Name()+".")
	var tag reflect.StructTag
	for _, name := range strings.Split(namespaceIndex.ReplaceAllString(path, ""), ".") {
		for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice || t.Kind() == reflect.Array || t.Kind() == reflect.Map {
			t = t.Elem()
		}
		if t.Kind() != reflect.Struct {
			return false
		}
		f, ok := t.FieldByName(name)
		if !ok {
			return false
		}
		t, tag = f.Type, f.Tag
	}
	rules := strings.Split(tag.Get("validate"), ",")
	for range namespaceIndex.FindAllString(e.StructField(), -1) { // an element has the rules after dive
		rules = rules[slices.Index(rules, "dive")+1:]
	}
	if i := slices.Index(rules, "dive"); i >= 0 {
		rules = rules[:i]
	}
	return slices.Contains(rules, "required")
}

// withoutBlanks returns v with each text of only spaces empty, in a copy, and
// reports whether v has one.
func withoutBlanks(v interface{}) (without interface{}, found bool) {
	switch v := v.(type) {
	case string:
		return "", v != "" && strings.TrimSpace(v) == ""
	case map[string]interface{}:
		c := v
		for key, value := range v {
			if value, ok := withoutBlanks(value); ok {
				if !found {
					c, found = maps.Clone(v), true
				}
				c[key] = value
			}
		}
		return c, found
	case []interface{}:
		c := v
		for i, value := range v {
			if value, ok := withoutBlanks(value); ok {
				if !found {
					c, found = slices.Clone(v), true
				}
				c[i] = value
			}
		}
		return c, found
	}
	return nil, false
}

// Raw returns the underlying map for direct access
func (a *ActionData) Raw() map[string]interface{} {
	if a.reads != nil {
		a.read(slices.Sorted(maps.Keys(a.raw))...)
	}
	return a.raw
}

// GetString extracts a string value.
// Returns empty string if key doesn't exist or value is not a string.
//
// DEPRECATED: Use GetStringOk for explicit error handling to distinguish
// between missing keys, type errors, and actual empty strings.
// This method will be removed in v0.3.0.
func (a *ActionData) GetString(key string) string {
	v, _ := a.GetStringOk(key)
	return v
}

// GetStringOk extracts a string value with explicit success indicator.
// Returns (value, true) if key exists and value is a string or number.
// Returns ("", false) if key doesn't exist or value cannot be converted to string.
//
// This method handles both string values and JSON numbers (float64), since the
// client converts the text "1" of a button or a data-* attribute to a number.
func (a *ActionData) GetStringOk(key string) (string, bool) {
	switch v := a.one(key).(type) {
	case string:
		return v, true
	case float64: // a JSON number: give back the text the client parsed it from
		return formatNumber(v), true
	}
	return "", false
}

// GetInt extracts an int value (JSON numbers are float64).
// Returns 0 if key doesn't exist or value is not a number.
//
// DEPRECATED: Use GetIntOk for explicit error handling to distinguish
// between missing keys, type errors, and actual zero values.
// This method will be removed in v0.3.0.
func (a *ActionData) GetInt(key string) int {
	v, _ := a.GetIntOk(key)
	return v
}

// GetIntOk extracts an int value with explicit success indicator.
// Returns (value, true) if key exists and value is a number or numeric string.
// Returns (0, false) if key doesn't exist or value cannot be parsed as int.
//
// Accepts native Go numeric types (int, int32, int64, float32, float64, etc.)
// and numeric strings from form fields and data-* attributes. Native numeric
// support matters for Session.TriggerAction, where callers pass Go-native
// values rather than JSON-unmarshaled ones. A string can have spaces around the
// number, and "1e3" is 1000.
//
// Overflow and bounds safety:
//
//   - Unsigned integers that exceed math.MaxInt on the current platform
//     return (0, false) rather than silently wrapping to a negative int.
//     This matters on 64-bit platforms for values in (math.MaxInt64,
//     math.MaxUint64] and on 32-bit platforms for values in (math.MaxInt32,
//     math.MaxUint32].
//   - int64 values outside [math.MinInt, math.MaxInt] return (0, false);
//     this only matters on 32-bit platforms.
//   - float values that are NaN, infinite, out of the int range, or
//     non-integer (e.g. 1.7) return (0, false). Silently truncating a
//     float to an int would hide caller mistakes when a map entry meant
//     for a string field or a float-typed field gets routed to GetInt.
func (a *ActionData) GetIntOk(key string) (int, bool) {
	switch v := a.one(key).(type) {
	case int:
		return v, true
	case int8:
		return int(v), true
	case int16:
		return int(v), true
	case int32:
		return int(v), true
	case int64:
		if v > math.MaxInt || v < math.MinInt {
			return 0, false
		}
		return int(v), true
	case uint:
		if v > math.MaxInt {
			return 0, false
		}
		return int(v), true
	case uint8:
		return int(v), true
	case uint16:
		return int(v), true
	case uint32:
		// On 64-bit platforms math.MaxInt == math.MaxInt64, and uint32's
		// max (4_294_967_295) is always within range — this check only
		// triggers on 32-bit builds, where uint32 can exceed math.MaxInt32.
		if uint64(v) > uint64(math.MaxInt) {
			return 0, false
		}
		return int(v), true
	case uint64:
		if v > math.MaxInt {
			return 0, false
		}
		return int(v), true
	case float32:
		return floatToIntOk(float64(v))
	case float64:
		return floatToIntOk(v)
	case string:
		if i, err := strconv.Atoi(wholeNumber(v)); err == nil {
			return i, true
		}
	}
	return 0, false
}

// floatToIntOk converts a float to int with strict bounds and integer
// checks. Rejects NaN, ±Inf, values outside the platform int range, and
// non-integer values (e.g. 1.7). See GetIntOk's doc comment for rationale.
func floatToIntOk(v float64) (int, bool) {
	// NaN takes the v != math.Trunc(v) branch (NaN != anything, including
	// NaN itself) and is rejected. ±Inf is rejected by the bounds checks.
	// math.MaxInt itself is no float64: it rounds up to a value out of the range.
	if v < math.MinInt || v >= -math.MinInt || v != math.Trunc(v) {
		return 0, false
	}
	return int(v), true
}

// GetFloat extracts a float64 value.
// Returns 0 if key doesn't exist or value is not a number.
//
// DEPRECATED: Use GetFloatOk for explicit error handling to distinguish
// between missing keys, type errors, and actual zero values.
// This method will be removed in v0.3.0.
func (a *ActionData) GetFloat(key string) float64 {
	v, _ := a.GetFloatOk(key)
	return v
}

// GetFloatOk extracts a float64 value with explicit success indicator.
// Returns (value, true) if key exists and value is a number or numeric string.
// Returns (0, false) if key doesn't exist or value cannot be parsed as float.
//
// Accepts native Go numeric types (int, int32, int64, float32, float64, etc.)
// and numeric strings from form fields and data-* attributes. Native numeric
// support matters for Session.TriggerAction, where callers pass Go-native
// values rather than JSON-unmarshaled ones. A string can have spaces around the
// number, and must be a finite decimal number.
//
// Precision note: float64 has a 53-bit mantissa, so integer values larger
// than 2^53 (int64 and uint64) lose precision during conversion. Callers
// needing exact large integer round-trips should use GetInt instead.
func (a *ActionData) GetFloatOk(key string) (float64, bool) {
	switch v := a.one(key).(type) {
	case float64:
		return v, true
	case float32:
		return float64(v), true
	case int:
		return float64(v), true
	case int8:
		return float64(v), true
	case int16:
		return float64(v), true
	case int32:
		return float64(v), true
	case int64:
		// Values outside [-2^53, 2^53] lose precision. See doc comment.
		return float64(v), true
	case uint:
		return float64(v), true
	case uint8:
		return float64(v), true
	case uint16:
		return float64(v), true
	case uint32:
		return float64(v), true
	case uint64:
		// Values above 2^53 lose precision. See doc comment.
		return float64(v), true
	case string:
		if f, ok := parseDecimal(v, 64); ok {
			return f, true
		}
	}
	return 0, false
}

// GetBool extracts a bool value.
// Returns false if key doesn't exist or value is not a bool, a number or a text.
//
// DEPRECATED: Use GetBoolOk for explicit error handling to distinguish
// between missing keys, type errors, and actual false values.
// This method will be removed in v0.3.0.
func (a *ActionData) GetBool(key string) bool {
	v, _ := a.GetBoolOk(key)
	return v
}

// GetBoolOk extracts a bool value with explicit success indicator.
// Returns (value, true) if key exists and has a bool, a number or a text.
// Returns (false, false) if the key doesn't exist, the text is empty, or the value
// is something else. Of a list, the last value counts.
//
//   - A text is false if it is "false", "0", "off" or "no", in any case and with
//     spaces around it. Each other text is true, because the value of a ticked
//     checkbox can be any text, for example "gold" or "2".
//   - A number is true if it is not 0. Every Go numeric width GetFloatOk accepts
//     is read the same way, since Session.TriggerAction takes a
//     map[string]interface{} a caller fills with native values. NaN and ±Inf are
//     rejected rather than read as true.
//
// So a checkbox reads the same on each way: the client sends a bool or the value,
// and a plain form sends the value ("on" if there is none), or nothing without a
// tick.
func (a *ActionData) GetBoolOk(key string) (bool, bool) {
	switch v := a.one(key).(type) {
	case bool:
		return v, true
	case string:
		return parseFormBool(v)
	}

	// Numbers, in every width GetFloatOk accepts. Non-zero is true, which is
	// how 1/0 flags read everywhere else. NaN and ±Inf are rejected: NaN != 0
	// is true in Go, so without this guard a corrupt value would arrive
	// looking exactly like a ticked box.
	if f, ok := a.GetFloatOk(key); ok && !math.IsNaN(f) && !math.IsInf(f, 0) {
		return f != 0, true
	}
	return false, false
}

// Has checks if a key exists
func (a *ActionData) Has(key string) bool {
	_, exists := a.raw[key]
	return exists
}

// Get returns the raw value for a key
func (a *ActionData) Get(key string) interface{} {
	return a.value(key)
}

// isValidRedirectURL reports whether rawURL is safe as a redirect target.
// It permits absolute-path references ("/dashboard") and relative references
// ("", ".", "./settings", "../list") so recipes mounted behind
// http.StripPrefix can redirect to their own mount via a relative Location the
// browser resolves against the un-stripped request URL.
//
// It rejects anything that could escape the current origin: protocol-relative
// URLs ("//evil.com"), backslash variants browsers fold to "//" ("/\evil.com",
// "\\evil.com"), and any URL carrying a scheme or host ("https://evil.com",
// "javascript:...", "mailto:..."). url.Parse treats a leading "scheme:" in a
// relative path (e.g. "foo:bar") as a scheme, so such targets are rejected;
// write "./foo:bar" to keep the colon in a path segment.
func isValidRedirectURL(rawURL string) bool {
	// Guard "//host" and the backslash variants ("/\host", "\\host", "\/host")
	// before parsing — url.Parse alone treats them as host-less relative paths,
	// but browsers fold the backslashes to "//" and follow them cross-origin.
	// http.Redirect cleans the path, so "/../\host" has the same effect.
	target, _, _ := strings.Cut(rawURL, "?")
	for _, u := range []string{target, path.Clean(target)} {
		if len(u) >= 2 && (u[0] == '/' || u[0] == '\\') && (u[1] == '/' || u[1] == '\\') {
			return false
		}
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	return u.Scheme == "" && u.Host == ""
}

// FieldError represents a validation error for a specific field
type FieldError struct {
	Field   string
	Message string
}

func (e FieldError) Error() string {
	return fmt.Sprintf("%s: %s", e.Field, e.Message)
}

// NewFieldError creates a field-specific error
func NewFieldError(field string, err error) FieldError {
	return FieldError{Field: field, Message: err.Error()}
}

// MultiError is a collection of field errors (implements error interface)
type MultiError []FieldError

func (m MultiError) Error() string {
	if len(m) == 0 {
		return ""
	}
	var msgs []string
	for _, err := range m {
		msgs = append(msgs, err.Error())
	}
	return strings.Join(msgs, "; ")
}

// formatFieldName converts PascalCase struct field names to human-readable display names.
// e.g., "PhoneNumber" → "Phone Number", "URL" → "URL", "Email" → "Email"
func formatFieldName(name string) string {
	if name == "" {
		return name
	}
	var result []rune
	runes := []rune(name)
	for i, r := range runes {
		if i > 0 && unicode.IsUpper(r) {
			// Insert space before uppercase if preceded by lowercase,
			// or if preceded by uppercase followed by lowercase (e.g., "URLField" → "URL Field")
			prev := runes[i-1]
			if unicode.IsLower(prev) {
				result = append(result, ' ')
			} else if unicode.IsUpper(prev) && i+1 < len(runes) && unicode.IsLower(runes[i+1]) {
				result = append(result, ' ')
			}
		}
		result = append(result, r)
	}
	return string(result)
}

var errorType = reflect.TypeOf((*error)(nil)).Elem()

// findFieldErrorMap returns the field errors in an action error whose type is
// a map from field name to error, so each entry shows beside its field.
// Validation libraries return this shape, for example ozzo-validation's
// validation.Errors, which PocketBase's app.Save returns. It walks %w
// wrapping and errors.Join branches and uses the first map it finds, sorts by
// key, skips nil entries, and returns nil when err holds no such map.
func findFieldErrorMap(err error) MultiError {
	if err == nil {
		return nil
	}
	v := reflect.ValueOf(err)
	t := v.Type()
	if t.Kind() == reflect.Map && t.Key().Kind() == reflect.String && t.Elem().Implements(errorType) {
		keys := v.MapKeys()
		sort.Slice(keys, func(i, j int) bool { return keys[i].String() < keys[j].String() })
		var m MultiError
		for _, k := range keys {
			ev := v.MapIndex(k)
			if (ev.Kind() == reflect.Interface || ev.Kind() == reflect.Pointer) && ev.IsNil() {
				continue // also a typed-nil pointer, whose Error() could panic
			}
			if fe, ok := ev.Interface().(error); ok {
				m = append(m, FieldError{Field: k.String(), Message: fe.Error()})
			}
		}
		if len(m) > 0 {
			return m
		}
	}
	switch u := err.(type) {
	case interface{ Unwrap() error }:
		return findFieldErrorMap(u.Unwrap())
	case interface{ Unwrap() []error }:
		for _, e := range u.Unwrap() {
			if m := findFieldErrorMap(e); len(m) > 0 {
				return m
			}
		}
	}
	return nil
}

// ValidationToMultiError converts go-playground/validator errors to MultiError
func ValidationToMultiError(err error) MultiError {
	var fieldErrors MultiError

	validationErrs, ok := err.(validator.ValidationErrors)
	if !ok {
		return fieldErrors
	}

	for _, e := range validationErrs {
		// Convert struct field name (e.g., "PasswordConfirmation") to snake_case
		// to match HTML form input names (e.g., "password_confirmation")
		structFieldName := e.Field()
		formFieldName := toSnakeCase(structFieldName)
		displayName := formatFieldName(structFieldName)

		var message string
		switch e.Tag() {
		case "required":
			message = fmt.Sprintf("%s is required", displayName)
		case "min":
			message = fmt.Sprintf("%s must be at least %s characters", displayName, e.Param())
		case "max":
			message = fmt.Sprintf("%s must be at most %s characters", displayName, e.Param())
		case "email":
			message = fmt.Sprintf("%s must be a valid email address", displayName)
		case "url":
			message = fmt.Sprintf("%s must be a valid URL", displayName)
		case "eqfield":
			message = fmt.Sprintf("%s must match %s", displayName, formatFieldName(e.Param()))
		default:
			message = fmt.Sprintf("%s is invalid", displayName)
		}

		fieldErrors = append(fieldErrors, FieldError{
			Field:   formFieldName, // Use snake_case to match HTML input names
			Message: message,
		})
	}

	return fieldErrors
}

// parseActionFromHTTP wraps internal/send.ParseActionFromHTTP for backward compatibility
func parseActionFromHTTP(r *http.Request) (message, error) {
	return send.ParseActionFromHTTP(r)
}

// parseActionFromWebSocket wraps internal/send.ParseActionFromWebSocket for backward compatibility
func parseActionFromWebSocket(data []byte) (message, error) {
	return send.ParseActionFromWebSocket(data)
}

// writeUpdateWebSocket wraps internal/send.WriteUpdateToWebSocket for backward compatibility
func writeUpdateWebSocket(conn send.ConnectionSender, update []byte) error {
	return send.WriteUpdateToWebSocket(conn, update)
}
