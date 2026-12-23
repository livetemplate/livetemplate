package livetemplate

import (
	"errors"
	"fmt"
	"slices"

	"github.com/livetemplate/livetemplate/internal/parse"
)

// Severity classifies a Diagnostic.
type Severity int

const (
	// SeverityError marks a problem that prevents a template from being served:
	// New returns an error for it.
	SeverityError Severity = iota
	// SeverityWarning is reserved for problems that degrade a template rather
	// than break it (the home for data-dependent checks a future sample-data
	// mode would surface — see the Validate doc).
	SeverityWarning
)

func (s Severity) String() string {
	if s == SeverityWarning {
		return "warning"
	}
	return "error"
}

// Diagnostic is one problem Validate found in a template. Line is the 1-based
// line in the supplied text (0 when the underlying parser did not report one).
//
// The shape is deliberately minimal: html/template's parse errors carry a line
// but no column, and the syntax-layer checks have no hint to offer, so neither
// field is included rather than shipped always-empty. A column and a hint would
// return as appended fields — so backward-compatibly — alongside the future
// sample-data mode (see Validate).
type Diagnostic struct {
	Line     int
	Severity Severity
	Message  string
}

// ValidateOption configures Validate. It is an Option, so Validate can take the
// options that New gets, such as WithFuncs.
type ValidateOption = Option

// WithValidateComponents is WithComponentTemplates. Give Validate the same sets as
// New. Without them, {{template "ns:name" .}} is reported as an unresolved template.
func WithValidateComponents(sets ...*TemplateSet) ValidateOption {
	return WithComponentTemplates(sets...)
}

const validateName = "__lvt_validate__"

// Validate parses templateText the way the live renderer does — against the
// framework's real function set, and the functions and component templates in
// opts — and returns the problems found. An empty slice means the template parses cleanly
// and New accepts it.
//
// At most one Diagnostic is returned per call today: the underlying parser stops
// at the first error rather than recovering to find more, so the slice is length
// 0 or 1. The slice shape anticipates the multi-error reporting a future
// recovering pass could add.
//
// The returned error is reserved for infrastructure failures (a component set
// that itself fails to parse, an internal fault): a template that does not parse
// is always reported as a Diagnostic, never as an error. This mirrors the shape
// of a linter — problems in the input are data, not errors.
//
// Validate today checks the syntax/composition layer: unclosed or malformed
// actions ({{range}}, {{if}}, {{with}}), unknown functions (checked against the
// framework's real builtins, which a downstream caller cannot enumerate), and
// unresolved component/composition templates. Data-dependent problems that only
// surface when the template is executed against a value are out of scope until a
// sample-data mode is added (SeverityWarning is reserved for them).
//
// Each call re-parses the supplied component sets from their fs.FS, which suits
// pre-serve / dev-time validation rather than per-keystroke use against a large
// component library. Line numbers refer to the supplied text.
func Validate(templateText string, opts ...ValidateOption) ([]Diagnostic, error) {
	_, err := New(validateName, append(slices.Clone(opts), WithParseText(templateText))...)
	if err == nil {
		return nil, nil
	}
	var fault *parse.Error
	if !errors.As(err, &fault) || fault.File != validateName {
		return nil, fmt.Errorf("livetemplate.Validate: %w", err)
	}
	return []Diagnostic{{Line: fault.Line, Severity: SeverityError, Message: fault.Msg}}, nil
}
