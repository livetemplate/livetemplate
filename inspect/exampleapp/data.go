package exampleapp

import (
	_ "embed"
	"encoding/json"
	"fmt"

	"github.com/livetemplate/livetemplate/inspect"
)

// Compiled is what Compile does with Template.
func Compiled() inspect.Template {
	return inspect.Template{Name: "page", Files: []inspect.File{{Name: "page.tmpl", Text: Template}}, Rules: map[string][]inspect.Decision{
		"f": {{Rule: "f0", At: "Page", Place: inspect.Place{File: "page.tmpl", Line: 1}, Applied: true, Because: "No page file has a {{define}}.", Code: inspect.Location{File: "internal/parse/inline.go", Func: "compose"}}},
		"a": {{Rule: "a2", At: "Page", Applied: true, Because: "The page has a <body>.", Code: inspect.Location{File: "internal/parse/region.go", Func: "cutLive"}}},
	}}
}

var (
	//go:embed data/answers.json
	answersJSON []byte
	//go:embed data/bug-622.json
	bug622JSON []byte
)

// Saved returns the two saved sets of the app. "example" is the five updates
// on v0.39.10 with the expected answers. "bug-622" is the same five updates
// on v0.39.6, where update 4 sent a wrong page.
func Saved() (map[string]inspect.Saved, error) {
	templates := []inspect.Template{Compiled()}
	bug := inspect.Saved{Templates: templates}
	example := inspect.Saved{Catalogue: inspect.Catalogue{Compile: inspect.Compile(), Stages: inspect.Stages()}, Templates: templates}
	for _, f := range []struct {
		name string
		data []byte
		into any
	}{
		{"answers.json", answersJSON, &example.Records},
		{"bug-622.json", bug622JSON, &bug},
	} {
		if err := json.Unmarshal(f.data, f.into); err != nil {
			return nil, fmt.Errorf("%s: %w", f.name, err)
		}
	}
	return map[string]inspect.Saved{"example": example, "bug-622": bug}, nil
}
