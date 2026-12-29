package livetemplate

import (
	"bytes"
	"errors"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/livetemplate/livetemplate/inspect"
)

// The tool lists the actions that a browser can send and the time of Mount. All of this runs
// only with WithInspect.

func inspectHandler(t *Template, controller any) inspect.Handler {
	return inspect.Handler{Template: t.name, Controller: strings.TrimPrefix(reflect.TypeOf(controller).String(), "*")}
}

// listActions gives the recorder each action method of a handler once, under the name of its
// canonical key, because "addItem" and "add_item" are one method.
func (h *liveHandler) listActions(state any) {
	rec := h.config.Template.config.Inspect
	if rec == nil {
		return
	}
	controller, stateType := reflect.TypeOf(h.config.Controller), reflect.TypeOf(state)
	if stateType.Kind() == reflect.Pointer {
		stateType = stateType.Elem()
	}
	var names []string
	for _, i := range buildMethodCacheNewSignature(controller, stateType) {
		names = append(names, canonicalActionKey(controller.Method(i).Name))
	}
	slices.Sort(names)
	rec.SetActions(inspectHandler(h.config.Template, h.config.Controller), slices.Compact(names), h.actionGuard != nil)
}

var (
	formElemRegex   = regexp.MustCompile(`(?is)<form\b([^>]*)>`)
	formActionRegex = regexp.MustCompile(`(?i)\slvt-form:action\s*=\s*["']([^"']*)`)
	fieldElemRegex  = regexp.MustCompile(`(?i)<(?:textarea|select)\b`)
	uploadRegex     = regexp.MustCompile(`(?i)\slvt-upload\s*=\s*["']([^"']+)`)
)

// offeredActions gives the actions that the client can send from this page without a script
// of the app. It errs to "offered".
func offeredActions(page string, actionAttrs *regexp.Regexp) map[string]bool {
	names := map[string]bool{}
	for name := range extractWiredActionNames(page, actionAttrs) {
		names[name] = true
	}
	add := func(name string) {
		if name != "" {
			names[canonicalActionKey(name)] = true
		}
	}
	// A button outside a form sends its name, also with type="button".
	for _, m := range buttonElemRegex.FindAllStringSubmatch(page, -1) {
		if attrs := parseHTMLAttributes(m[1]); !strings.EqualFold(attrs["type"], "reset") {
			add(attrs["name"])
		}
	}
	// The end of an upload runs this method.
	for _, m := range uploadRegex.FindAllStringSubmatch(page, -1) {
		add("upload_" + m[1] + "_complete")
	}
	for _, m := range formElemRegex.FindAllStringSubmatch(page, -1) {
		attrs := parseHTMLAttributes(m[1])
		named := attrs["name"]
		add(named)
		if explicit := formActionRegex.FindStringSubmatch(m[1]); explicit != nil {
			named = explicit[1]
			add(named)
		}
		if named == "" {
			add("submit")
		}
	}
	hasField := fieldElemRegex.MatchString(page)
	for _, m := range inputElemRegex.FindAllStringSubmatch(page, -1) {
		attrs := parseHTMLAttributes(m[1])
		if attrs["name"] == "lvt-action" {
			add(attrs["value"]) // a form without JavaScript names its action in this field
		}
		switch strings.ToLower(attrs["type"]) {
		case "hidden", "submit", "button", "reset", "image":
		default:
			hasField = true
		}
	}
	if hasField {
		add(CapabilityChange) // the client sends it for a field
	}
	if strings.Contains(page, "lvt-scroll-sentinel") {
		add("load_more")
	}
	return names
}

// ran keeps that the method of an action ran. It did not if there is none, or if the guard
// refused.
func (tr *updateTrace) ran(h *liveHandler, action string, err error) {
	var refused *actionRefusedError
	if tr == nil || err == errNoAction || errors.As(err, &refused) {
		return
	}
	tr.handler, tr.method = inspectHandler(h.config.Template, h.config.Controller), canonicalActionKey(action)
}

// app tells the recorder which method ran, and what the page offers from now on.
func (tr *updateTrace) app() {
	if tr.method != "" {
		tr.rec.Ran(tr.browser, tr.handler, tr.method)
	}
	if tr.html != "" {
		tr.rec.Offers(tr.browser, offeredActions(tr.html, tr.actionAttrs))
	}
}

// pageCopy keeps the page that it writes, for offers.
type pageCopy struct {
	http.ResponseWriter
	page bytes.Buffer
}

func (c *pageCopy) Write(b []byte) (int, error) {
	c.page.Write(b)
	return c.ResponseWriter.Write(b)
}

// mount calls Mount. The tool shows its time, without the work of Async.
func (h *liveHandler) mount(state any, ctx *Context) (any, error) {
	mount := func() (any, error) {
		state, err := callBeforeMount(state, ctx)
		if err != nil {
			return state, err
		}
		return callMount(h.config.Controller, state, ctx)
	}
	rec := h.config.Template.config.Inspect
	if rec == nil {
		return mount()
	}
	start := time.Now()
	next, err := mount()
	if _, has := reflect.TypeOf(h.config.Controller).MethodByName("Mount"); has || hasBeforeMount(state) {
		rec.Mounted(inspectHandler(h.config.Template, h.config.Controller), time.Since(start), len(ctx.pendingAsync) > 0)
	}
	return next, err
}
