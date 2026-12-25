package livetemplate

import (
	"encoding/json"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

type tagsState struct {
	Lang, Theme string
	Dark, Open  bool
}

// TestLiveTags: a message has the attributes of <html> and <body> that changed. The
// first one has all attributes of a tag with an action.
func TestLiveTags(t *testing.T) {
	const end = `<p>{{.Lang}}</p></body></html>`
	de, dark := tagsState{Lang: "de"}, tagsState{Lang: "de", Dark: true}
	for _, c := range []struct {
		name, page string
		states     []tagsState
		want       []string
	}{
		{"two tags", `<!DOCTYPE html><html lang="{{.Lang}}" dir="ltr"><head><title>x</title></head><body class="page{{if .Dark}} dark{{end}}"{{if .Open}} data-open{{end}}>` + end,
			[]tagsState{de, de, dark, {Lang: "en", Dark: true, Open: true}, dark},
			[]string{`{"body":{"class":"page"},"html":{"dir":"ltr","lang":"de"}}`, ``, `{"body":{"class":"page dark"}}`, `{"body":{"data-open":""},"html":{"lang":"en"}}`, `{"body":{"data-open":null},"html":{"lang":"de"}}`}},
		{"no action", `<!DOCTYPE html><html lang="en"><head><title>{{.Lang}}</title></head><body class="a">` + end,
			[]tagsState{de, dark}, []string{``, ``}},
		{"all attributes go away", `<html><body {{if .Dark}}class="dark"{{end}}>` + end,
			[]tagsState{dark, de, dark}, []string{`{"body":{"class":"dark"}}`, `{"body":{"class":null}}`, `{"body":{"class":"dark"}}`}},
		{"nothing at the start", `<html><body {{if .Dark}}class="dark"{{end}}>` + end,
			[]tagsState{de}, []string{`{"body":{}}`}},
		{"two <html> tags", `{{if .Dark}}<html class="dark">{{else}}<html lang="{{.Lang}}">{{end}}<head></head><body>` + end,
			[]tagsState{de, dark}, []string{`{"html":{"lang":"de"}}`, `{"html":{"class":"dark","lang":null}}`}},
		{"the tag ends after the branch", `{{if .Dark}}<html class="dark"{{else}}<html{{end}} data-x="a>b"><head></head><body>` + end,
			[]tagsState{de, dark}, []string{`{"html":{"data-x":"a\u003eb"}}`, `{"html":{"class":"dark"}}`}},
		{"a called template", `{{define "top"}}<html lang="{{.Lang}}">{{end}}{{template "top" .}}<body>` + end,
			[]tagsState{de, {Lang: "en"}}, []string{`{"html":{"lang":"de"}}`, `{"html":{"lang":"en"}}`}},
		{"a variable", `{{$l := .Lang}}<html lang="{{$l}}"><head>{{if .Dark}}{{$l = "x"}}{{end}}<title>t</title></head><body lang="{{$l}}">` + end,
			[]tagsState{de, dark}, []string{`{"body":{"lang":"de"},"html":{"lang":"de"}}`, `{"body":{"lang":"x"}}`}},
		{"one action around both tags", `{{define "h"}}<html lang="{{.Lang}}"><head><title>{{.Lang}}</title></head>{{end}}{{template "h" $}}<body>` + end,
			[]tagsState{de, {Lang: "en"}}, []string{`{"html":{"lang":"de"}}`, `{"html":{"lang":"en"}}`}},
		{"a quote that both branches open", `{{if .Dark}}<html class='a{{else}}<html class='b{{end}}>' lang="{{.Lang}}"><head></head><body>` + end,
			[]tagsState{de}, []string{``}},
		{"the tag two times", `<html lang="{{.Lang}}"><html class="{{.Lang}}" lang="x"><body>` + end,
			[]tagsState{de}, []string{`{"html":{"class":"de","lang":"de"}}`}},
		{"a comment and a script before the tag", `<!-- <html lang="{{.Lang}}"> --><html><head><script>"<body {{.Lang}}>"</script></head><body>` + end,
			[]tagsState{de}, []string{``}},
		{"a fragment", `<p lang="{{.Lang}}">x</p>`, []tagsState{de}, []string{``}},
	} {
		t.Run(c.name, func(t *testing.T) {
			tmpl, err := New("page", WithParseText(c.page))
			if err != nil {
				t.Fatal(err)
			}
			page := tmpl.NewPage()
			for i, state := range c.states {
				message, err := sendTo(page, state)
				if err != nil {
					t.Fatal(err)
				}
				got := ""
				if message.Tags != nil {
					b, err := json.Marshal(message.Tags)
					if err != nil {
						t.Fatal(err)
					}
					got = string(b)
				}
				if got != c.want[i] {
					t.Errorf("message %d has %s, want %s", i+1, got, c.want[i])
				}
			}
		})
	}
}

// TestTagsOnWrapper: the first page has the attributes that the server gave to <html>
// and <body> on the wrapper, because a script in the head can change the tags before
// the client starts.
func TestTagsOnWrapper(t *testing.T) {
	for _, c := range []struct{ name, page, want string }{
		{"one tag", `<html lang="{{.Lang}}" data-x="light"><head></head><body class="a"><p></p></body></html>`, `{"html":{"data-x":"light","lang":"d\"\u003ce"}}`},
		{"no action in a tag", `<html lang="en"><head><title>{{.Lang}}</title></head><body><p>{{.Lang}}</p></body></html>`, ``},
		{"a fragment", `<p>{{.Lang}}</p>`, ``},
	} {
		t.Run(c.name, func(t *testing.T) {
			tmpl, err := New("page", WithParseText(c.page))
			if err != nil {
				t.Fatal(err)
			}
			var page strings.Builder
			if err := tmpl.Execute(&page, tagsState{Lang: `d"<e`}); err != nil {
				t.Fatal(err)
			}
			doc, err := html.Parse(strings.NewReader(page.String()))
			if err != nil {
				t.Fatal(err)
			}
			got := ""
			for n := range doc.Descendants() {
				for _, a := range n.Attr {
					if a.Key == "data-lvt-tags" {
						if !strings.Contains(page.String(), `data-lvt-id="`) || n.Data != "div" {
							t.Errorf("<%s> has the attributes, want the wrapper", n.Data)
						}
						got = a.Val
					}
				}
			}
			if got != c.want {
				t.Errorf("the wrapper has %s, want %s", got, c.want)
			}
		})
	}
}
