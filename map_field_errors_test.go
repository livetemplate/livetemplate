package livetemplate

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

// fieldErrs has the shape of ozzo-validation's validation.Errors, which
// PocketBase's app.Save returns.
type fieldErrs map[string]error

func (e fieldErrs) Error() string { return fmt.Sprintf("%d field errors", len(e)) }

func TestFindFieldErrorMap(t *testing.T) {
	errs := fieldErrs{"title": errors.New("cannot be blank"), "email": errors.New("must be unique"), "skip": nil}
	want := MultiError{{Field: "email", Message: "must be unique"}, {Field: "title", Message: "cannot be blank"}}

	for name, err := range map[string]error{
		"bare":     errs,
		"wrapped":  fmt.Errorf("save task: %w", errs),
		"joined":   errors.Join(errors.New("other"), fmt.Errorf("save: %w", errs)),
		"two maps": errors.Join(errs, fieldErrs{"other": errors.New("second map")}), // the first map wins
	} {
		if got := findFieldErrorMap(err); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: findFieldErrorMap = %#v, want %#v", name, got, want)
		}
	}

	for name, err := range map[string]error{
		"plain": errors.New("boom"),
		"nil":   nil,
		"empty": fieldErrs{},
		"nils":  fieldErrs{"a": nil},
	} {
		if got := findFieldErrorMap(err); got != nil {
			t.Errorf("%s: findFieldErrorMap = %#v, want nil", name, got)
		}
	}
}

type mapErrState struct{ Title string }
type mapErrController struct{}

func (c *mapErrController) Save(s mapErrState, ctx *Context) (mapErrState, error) {
	return s, fmt.Errorf("save: %w", fieldErrs{"title": errors.New("cannot be blank")})
}

func TestMapError_BecomesFieldErrors(t *testing.T) {
	_, wsURL, _ := setupTopicServerH(t, &mapErrController{}, AsState(&mapErrState{}),
		`<form><input name="title" {{.lvt.AriaInvalid "title"}}>{{.lvt.ErrorTag "title"}}</form>`,
		WithAuthenticator(&fixedGroupAuth{groupID: "g"}))
	ws := connectWS(t, wsURL)
	defer func() { _ = ws.Close() }()
	frames := wsFrameReader(t, ws)

	sendWSAction(t, ws, "save", map[string]interface{}{"title": ""})
	select {
	case body := <-frames:
		if !strings.Contains(body, "cannot be blank") || !strings.Contains(body, "aria-invalid") {
			t.Errorf("frame = %s, want the field error and aria-invalid on title", body)
		}
		if strings.Contains(body, "save:") {
			t.Errorf("frame shows the wrapped error as a general error: %s", body)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no frame after the action")
	}
}

type ptrFieldErr struct{ msg string }

func (e *ptrFieldErr) Error() string { return e.msg }

type ptrFieldErrs map[string]*ptrFieldErr

func (m ptrFieldErrs) Error() string { return "invalid" }

// A typed-nil pointer entry is skipped, not dereferenced.
func TestFindFieldErrorMap_TypedNilEntry(t *testing.T) {
	got := findFieldErrorMap(ptrFieldErrs{"title": {msg: "required"}, "email": nil})
	want := MultiError{{Field: "title", Message: "required"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("findFieldErrorMap = %#v, want %#v", got, want)
	}
}
