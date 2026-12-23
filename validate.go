package livetemplate

import (
	"errors"
	"fmt"
	"testing/fstest"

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

type validateConfig struct {
	components []*TemplateSet
}

// ValidateOption configures Validate.
type ValidateOption func(*validateConfig)

// WithValidateComponents makes the given component template sets available to
// Validate, so a template that invokes {{template "ns:name" .}} resolves the
// same way it does at serve time. Pass the same sets you pass to
// New(WithComponentTemplates(...)); without them, a component reference is
// (correctly) reported as an unresolved template.
func WithValidateComponents(sets ...*TemplateSet) ValidateOption {
	return func(c *validateConfig) { c.components = append(c.components, sets...) }
}

const (
	validateName = "__lvt_validate__"
	validateFile = "__lvt_validate__.tmpl"
)

// Validate parses templateText the way the live renderer does — against the
// framework's real function set and any supplied component templates — and
// returns the problems found. An empty slice means the template parses cleanly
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
	var cfg validateConfig
	for _, o := range opts {
		o(&cfg)
	}

	// Compile the text as a file in memory, with the components, as New does.
	memFS := fstest.MapFS{validateFile: {Data: []byte(templateText)}}
	newOpts := []Option{
		WithComponentTemplates(cfg.components...),
		WithParseFS(memFS, validateFile),
	}

	_, err := New(validateName, newOpts...)
	if err == nil {
		return nil, nil
	}
	var fault *parse.Error
	if !errors.As(err, &fault) || fault.File != validateFile {
		return nil, fmt.Errorf("livetemplate.Validate: %w", err)
	}
	return []Diagnostic{{Line: fault.Line, Severity: SeverityError, Message: fault.Msg}}, nil
}
