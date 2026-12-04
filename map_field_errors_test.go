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

func TestMapFieldErrors(t *testing.T) {
	errs := fieldErrs{"title": errors.New("cannot be blank"), "email": errors.New("must be unique"), "skip": nil}
	want := MultiError{{Field: "email", Message: "must be unique"}, {Field: "title", Message: "cannot be blank"}}

	for name, err := range map[string]error{
		"bare":    errs,
		"wrapped": fmt.Errorf("save task: %w", errs),
		"joined":  errors.Join(errors.New("other"), fmt.Errorf("save: %w", errs)),
	} {
		got := mapFieldErrors(err)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: mapFieldErrors = %#v, want %#v", name, got, want)
		}
	}

	plain := errors.New("boom")
	if got := mapFieldErrors(plain); got != plain {
		t.Errorf("a plain error changed: %v", got)
	}
	if got := mapFieldErrors(nil); got != nil {
		t.Errorf("nil changed: %v", got)
	}
	empty := fieldErrs{}
	if got := mapFieldErrors(empty); !reflect.DeepEqual(got, empty) {
		t.Errorf("an empty map error changed: %#v", got)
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
