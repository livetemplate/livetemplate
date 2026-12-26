package livetemplate

import (
	"encoding"
	"encoding/json"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"sync"

	jsoniter "github.com/json-iterator/go"
	"github.com/livetemplate/livetemplate/internal/jsonutil"
)

// =============================================================================
// Controller+State Pattern Types
// =============================================================================

// State is the interface for session state that can be persisted.
// The serialization requirement ensures state contains only pure data.
// Use AsState[T]() for zero-boilerplate implementation.
//
// Controllers hold dependencies (DB, Logger, etc.) and are never cloned.
// State holds pure data and is cloned per session via serialization.
type State interface {
	encoding.BinaryMarshaler
	encoding.BinaryUnmarshaler
	Inner() any // Returns the underlying value for framework use
}

// AsState wraps a plain struct pointer to satisfy the State interface.
// Panics if the state type contains dependency fields (e.g., *sql.DB,
// *slog.Logger) that belong in the controller. Checks direct fields,
// nested structs, pointer-to-struct fields, and slice/array/map element
// types. Uses JSON serialization by default. For custom serialization,
// implement the State interface directly on your type.
//
// The check is best-effort: it matches a fixed set of known stdlib
// dependency types. Custom wrappers (e.g., type AppDB struct{ *sql.DB })
// or third-party types (e.g., *pgxpool.Pool) are not caught.
// Use AssertPureState[T]() in tests for stricter validation.
//
// Example:
//
//	state := AsState(&TodoState{})
//	handler := tmpl.Handle(&TodoController{DB: db}, state)
func AsState[T any](s *T) State {
	if err := validatePureState[T](); err != nil {
		panic(fmt.Sprintf("livetemplate.AsState: %v", err))
	}
	return &jsonState[T]{value: s, persistFields: detectPersistFields[T]()}
}

var pureStateCache sync.Map // reflect.Type → error (nil for pure)

func validatePureState[T any]() error {
	var zero T
	typ := reflect.TypeOf(zero)
	if typ == nil {
		return nil
	}
	if cached, ok := pureStateCache.Load(typ); ok {
		// A nil error stored as any produces a nil interface value,
		// so the nil check correctly handles the "type is pure" case.
		if cached == nil {
			return nil
		}
		return cached.(error)
	}
	err := validatePureStateType(typ, "", make(map[reflect.Type]bool))
	pureStateCache.Store(typ, err)
	return err
}

func validatePureStateType(typ reflect.Type, path string, visited map[reflect.Type]bool) error {
	if typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	if typ.Kind() != reflect.Struct {
		return nil
	}
	if visited[typ] {
		return nil
	}
	visited[typ] = true
	for i := range typ.NumField() {
		field := typ.Field(i)
		fieldPath := field.Name
		if path != "" {
			fieldPath = path + "." + field.Name
		}
		if err := checkFieldType(field.Type, fieldPath, visited); err != nil {
			return err
		}
	}
	return nil
}

func checkFieldType(ft reflect.Type, fieldPath string, visited map[reflect.Type]bool) error {
	// isDependencyType only matches pointer/interface kinds; value-type structs
	// fall through to recursive descent below.
	if isDependencyType(ft) {
		return fmt.Errorf("field %s appears to be a dependency (%s) - move to controller",
			fieldPath, ft.String())
	}
	switch ft.Kind() {
	case reflect.Struct:
		return validatePureStateType(ft, fieldPath, visited)
	case reflect.Pointer:
		if ft.Elem().Kind() == reflect.Struct {
			return validatePureStateType(ft.Elem(), fieldPath, visited)
		}
	case reflect.Slice, reflect.Array:
		return checkFieldType(ft.Elem(), fieldPath+"[]", visited)
	case reflect.Map:
		if err := checkFieldType(ft.Key(), fieldPath+"[key]", visited); err != nil {
			return err
		}
		return checkFieldType(ft.Elem(), fieldPath+"[value]", visited)
	}
	return nil
}

func isDependencyType(typ reflect.Type) bool {
	if typ.Kind() != reflect.Pointer && typ.Kind() != reflect.Interface {
		return false
	}
	name := typ.String()
	patterns := []string{
		"*sql.DB", "*sql.Tx", "*sql.Conn",
		"*slog.Logger", "*log.Logger",
		"*http.Client",
		"*redis.Client",
		"io.Writer", "io.Reader",
	}
	for _, p := range patterns {
		if name == p {
			return true
		}
	}
	return false
}

// persistableState is an internal interface for selective state persistence.
// Implemented by jsonState[T] when the state type has lvt:"persist" tagged fields.
// Used by mount.go to determine persistence behavior.
type persistableState interface {
	HasPersistFields() bool
	PersistFields() []persistFieldInfo
	EncodePersistFields(state interface{}) (*encodedFields, error)
	InjectPersistFields(raw map[string]json.RawMessage) (interface{}, error)
	HasSyncFields() bool
	MergeFields(state interface{}, raw map[string]json.RawMessage, take func(persistFieldInfo) bool) (interface{}, error)
}

// jsonState is the generic wrapper implementing State with JSON serialization.
// It also detects lvt:"persist" tags at construction time for selective persistence.
type jsonState[T any] struct {
	value         *T
	persistFields []persistFieldInfo // cached at AsState() time; nil if no persist tags
}

// persistFieldInfo holds metadata for a field tagged with lvt:"persist".
type persistFieldInfo struct {
	jsonName string // JSON tag name used for serialization
	key      []byte // jsonName as a JSON string
	index    int    // Field index in struct
	sync     bool   // tagged lvt:"persist,sync"
}

func (s *jsonState[T]) MarshalBinary() ([]byte, error) {
	return jsonutil.API.Marshal(s.value)
}

func (s *jsonState[T]) UnmarshalBinary(data []byte) error {
	return jsonutil.API.Unmarshal(data, s.value)
}

func (s *jsonState[T]) Inner() any {
	return s.value
}

// HasPersistFields returns true if the state type has any lvt:"persist" tagged fields.
func (s *jsonState[T]) HasPersistFields() bool {
	return len(s.persistFields) > 0
}

// PersistFields returns the tagged fields, in the order of EncodePersistFields.
func (s *jsonState[T]) PersistFields() []persistFieldInfo { return s.persistFields }

// encodedFields has the JSON of each stored field, in the memory of a stream that free
// gives back.
type encodedFields struct {
	info   []persistFieldInfo
	prints []uint64 // see fieldPrint
	ends   []uint64
	stream *jsoniter.Stream
}

func (e *encodedFields) free() { jsonutil.API.ReturnStream(e.stream) }

func (e *encodedFields) value(i int) []byte {
	start := uint64(0)
	if i > 0 {
		start = e.ends[i-1]
	}
	return e.stream.Buffer()[start:e.ends[i]]
}

// all gives the JSON of a storedPage.
func (e *encodedFields) all() []byte {
	size := len(e.stream.Buffer()) + 1
	for _, f := range e.info {
		size += len(f.key) + 2
	}
	b := append(make([]byte, 0, size), '{')
	for i, f := range e.info {
		if i > 0 {
			b = append(b, ',')
		}
		b = append(append(append(b, f.key...), ':'), e.value(i)...)
	}
	return append(b, '}')
}

// EncodePersistFields encodes each tagged field of a state one time.
func (s *jsonState[T]) EncodePersistFields(state interface{}) (*encodedFields, error) {
	v := reflect.ValueOf(state)
	if v.Kind() == reflect.Pointer {
		v = v.Elem()
	}
	n := len(s.persistFields)
	numbers := make([]uint64, 2*n)
	e := &encodedFields{info: s.persistFields, prints: numbers[:n:n], ends: numbers[n:], stream: jsonutil.API.BorrowStream(nil)}
	for i, f := range s.persistFields {
		e.stream.WriteVal(v.Field(f.index).Interface())
		if err := e.stream.Error; err != nil {
			e.free()
			return nil, err
		}
		e.ends[i] = uint64(e.stream.Buffered())
		e.prints[i] = fieldPrint(e.value(i))
	}
	return e, nil
}

// HasSyncFields reports whether any field is tagged lvt:"persist,sync".
func (s *jsonState[T]) HasSyncFields() bool {
	return slices.ContainsFunc(s.persistFields, func(f persistFieldInfo) bool { return f.sync })
}

// InjectPersistFields creates a zero-value state and deserializes the stored fields into it.
// Only persist-tagged fields are populated; all other fields remain at zero values.
// Returns the state as a value type (not pointer).
func (s *jsonState[T]) InjectPersistFields(raw map[string]json.RawMessage) (interface{}, error) {
	var zero T
	return s.applyFields(zero, raw, func(persistFieldInfo) bool { return true })
}

// MergeFields returns a copy of state with the persist fields that take accepts
// replaced from raw. A field that raw does not hold, and every other field,
// keeps the value it has in state.
func (s *jsonState[T]) MergeFields(state interface{}, raw map[string]json.RawMessage, take func(persistFieldInfo) bool) (interface{}, error) {
	current, ok := state.(T)
	if p, isPtr := state.(*T); isPtr && p != nil {
		current, ok = *p, true
	}
	if !ok {
		return nil, fmt.Errorf("failed to merge stored fields: state is %T", state)
	}
	return s.applyFields(current, raw, take)
}

// applyFields replaces the persist-tagged fields of state that take accepts from raw.
func (s *jsonState[T]) applyFields(state T, raw map[string]json.RawMessage, take func(persistFieldInfo) bool) (interface{}, error) {
	rv := reflect.ValueOf(&state).Elem()
	for _, f := range s.persistFields {
		if !take(f) {
			continue
		}
		fieldData, ok := raw[f.jsonName]
		fv := rv.Field(f.index)
		if !ok || !fv.CanSet() {
			continue
		}
		// Zero first: Unmarshal into a map that holds entries keeps them.
		fv.SetZero()
		// A field that was nil at save time was written as JSON null, and jsoniter
		// decodes null into a ZERO-LENGTH RawMessage (encoding/json yields the literal
		// "null"). Feeding those empty bytes to Unmarshal below errors — and the error
		// discards the ENTIRE restored state, so a single nil map would drop every other
		// persist field on reconnect. Null carries nothing to apply: the field keeps
		// the zero value, which is exactly what it round-trips to.
		if len(fieldData) == 0 {
			continue
		}
		if err := jsonutil.API.Unmarshal(fieldData, fv.Addr().Interface()); err != nil {
			return nil, fmt.Errorf("failed to deserialize persist field %q: %w", f.jsonName, err)
		}
	}
	return state, nil
}

// detectPersistFields returns the fields of a struct type tagged lvt:"persist"
// or lvt:"persist,sync".
func detectPersistFields[T any]() []persistFieldInfo {
	var zero T
	t := reflect.TypeOf(zero)
	if t == nil {
		return nil
	}
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return nil
	}
	var fields []persistFieldInfo
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		persist, sync := parseStateTag(f.Tag.Get(stateTag), f.Name, t.Name())
		if persist {
			// Skip unexported fields — they can't be serialized
			if !f.IsExported() {
				slog.Warn("lvt:\"persist\" on unexported field is ignored",
					slog.String("field", f.Name),
					slog.String("type", t.Name()))
				continue
			}
			// Skip json:"-" fields — they can't round-trip through JSON
			jt := f.Tag.Get("json")
			if jt == "-" {
				slog.Warn("lvt:\"persist\" on json:\"-\" field is ignored (cannot serialize)",
					slog.String("field", f.Name),
					slog.String("type", t.Name()))
				continue
			}
			jsonName := f.Name
			if jt != "" {
				parts := strings.Split(jt, ",")
				if parts[0] != "" && parts[0] != "-" {
					jsonName = parts[0]
				}
			}
			key, _ := json.Marshal(jsonName) // a string always encodes
			fields = append(fields, persistFieldInfo{jsonName: jsonName, key: key, index: i, sync: sync})
		}
	}
	return fields
}

// =============================================================================
// Selective Persistence via lvt:"persist" Tag
// =============================================================================

// stateTag is the struct tag key for LiveTemplate field annotations.
const stateTag = "lvt"

// persistTagValue marks a field for persistence to SessionStore.
// Fields with this tag survive page refresh; fields without it are ephemeral
// (zero value on reload, loaded by Mount() from DB or URL params).
const persistTagValue = "persist"

// syncTagValue, after persistTagValue, makes a field also follow the session's
// other open tabs: lvt:"persist,sync".
const syncTagValue = "sync"

// parseStateTag reads the words of an lvt tag and logs a tag that it does not
// fully understand. A field with the word "persist" persists even then, so a
// typo in another word does not lose data on a reload.
func parseStateTag(tag, fieldName, typeName string) (persist, sync bool) {
	if tag == "" {
		return false, false
	}
	unknown := false
	for _, word := range strings.Split(tag, ",") {
		switch strings.TrimSpace(word) {
		case persistTagValue:
			persist = true
		case syncTagValue:
			sync = true
		default:
			unknown = true
		}
	}
	if unknown || !persist {
		slog.Warn("Invalid lvt tag",
			slog.String("field", fieldName),
			slog.String("type", typeName),
			slog.String("got", tag),
			slog.String("valid_values", `"persist" or "persist,sync"`),
			slog.Bool("field_persists", persist))
	}
	return persist, persist && sync
}
