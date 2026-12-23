package livetemplate_test

import (
	"bytes"
	"html/template"
	"regexp"
	"strings"
	"testing"

	"github.com/livetemplate/livetemplate"
)

// TestClientVersionIsSemver guards against a malformed pin (e.g. a stray "v"
// prefix or "latest"), which would produce a broken CDN URL.
func TestClientVersionIsSemver(t *testing.T) {
	if !regexp.MustCompile(`^\d+\.\d+\.\d+$`).MatchString(livetemplate.ClientVersion) {
		t.Fatalf("ClientVersion %q is not a bare semver (want MAJOR.MINOR.PATCH, no leading v)", livetemplate.ClientVersion)
	}
}

// TestClientURLsArePinned is the core regression guard for B2: the client URLs
// must be HTTPS, carry the exact pinned ClientVersion, and never fall back to
// the unpinned "@latest" tag (the wire-incompat footgun this constant replaces).
func TestClientURLsArePinned(t *testing.T) {
	for name, url := range map[string]string{
		"ClientScriptURL": livetemplate.ClientScriptURL,
		"ClientStyleURL":  livetemplate.ClientStyleURL,
	} {
		if !strings.HasPrefix(url, "https://") {
			t.Errorf("%s = %q: must be HTTPS", name, url)
		}
		if strings.Contains(url, "@latest") {
			t.Errorf("%s = %q: must not use the unpinned @latest tag", name, url)
		}
		if !strings.Contains(url, "@"+livetemplate.ClientVersion+"/") {
			t.Errorf("%s = %q: must pin @%s", name, url, livetemplate.ClientVersion)
		}
	}
}

// TestClientURLsPointAtBundleFiles locks the specific artifact paths so a typo
// (e.g. dropping the dist/ prefix, or pointing CSS at dist/) is caught here
// rather than as a 404 in a browser.
func TestClientURLsPointAtBundleFiles(t *testing.T) {
	if !strings.HasSuffix(livetemplate.ClientScriptURL, "/dist/livetemplate-client.browser.js") {
		t.Errorf("ClientScriptURL = %q: want suffix /dist/livetemplate-client.browser.js", livetemplate.ClientScriptURL)
	}
	// The stylesheet lives at the package root, not under dist/.
	if !strings.HasSuffix(livetemplate.ClientStyleURL, "/livetemplate.css") {
		t.Errorf("ClientStyleURL = %q: want suffix /livetemplate.css", livetemplate.ClientStyleURL)
	}
	if strings.Contains(livetemplate.ClientStyleURL, "/dist/") {
		t.Errorf("ClientStyleURL = %q: stylesheet is at the package root, not under dist/", livetemplate.ClientStyleURL)
	}
}

// TestClientURLTemplateFuncsRender is the end-to-end proof of the consumption
// path: a full-HTML document can reference lvtClientScriptURL / lvtClientStyleURL
// with no per-app State field or Funcs registration, and they render the pinned
// URLs.
func TestClientURLTemplateFuncsRender(t *testing.T) {
	const doc = `<!DOCTYPE html><html><head>` +
		`<link rel="stylesheet" href="{{lvtClientStyleURL}}">` +
		`</head><body><script src="{{lvtClientScriptURL}}" defer></script></body></html>`

	// html/template refuses a template that calls a function that it does not have,
	// so this fails if New does not add the functions of the framework.
	master, err := livetemplate.New("client-funcs-test", livetemplate.WithParseText(doc))
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	var buf bytes.Buffer
	if err := master.Execute(&buf, nil); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	html := buf.String()
	if !strings.Contains(html, livetemplate.ClientScriptURL) {
		t.Errorf("rendered HTML missing ClientScriptURL %q:\n%s", livetemplate.ClientScriptURL, html)
	}
	if !strings.Contains(html, livetemplate.ClientStyleURL) {
		t.Errorf("rendered HTML missing ClientStyleURL %q:\n%s", livetemplate.ClientStyleURL, html)
	}
}

// TestClientURLTemplateFuncsAreOverridable: a function of WithFuncs replaces one of
// the framework with the same name, as client_assets.go says. An app that serves
// the client itself uses this to point lvtClientScriptURL at its own path.
func TestClientURLTemplateFuncsAreOverridable(t *testing.T) {
	const doc = `<script src="{{lvtClientScriptURL}}"></script>`
	const selfHosted = "/assets/livetemplate-client.js"

	master, err := livetemplate.New("client-funcs-override-test", livetemplate.WithFuncs(template.FuncMap{
		"lvtClientScriptURL": func() string { return selfHosted },
	}), livetemplate.WithParseText(doc))
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	var buf bytes.Buffer
	if err := master.Execute(&buf, nil); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	html := buf.String()
	if !strings.Contains(html, selfHosted) {
		t.Errorf("override did not win: want %q in rendered HTML:\n%s", selfHosted, html)
	}
	if strings.Contains(html, livetemplate.ClientScriptURL) {
		t.Errorf("framework default leaked through despite override: %q in:\n%s", livetemplate.ClientScriptURL, html)
	}
}
