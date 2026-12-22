package exampleapp

import (
	_ "embed"
	"encoding/json"
	"fmt"

	"github.com/livetemplate/livetemplate/inspect"
)

var (
	//go:embed data/catalogue.json
	catalogueJSON []byte
	//go:embed data/answers.json
	answersJSON []byte
	//go:embed data/bug-622.json
	bug622JSON []byte
)

// Saved returns the two saved sets of the app. "example" is the five updates
// on v0.39.10 with the expected answers. "bug-622" is the same five updates
// on v0.39.6, where update 4 sent a wrong page.
func Saved() (map[string]inspect.Saved, error) {
	var example, bug inspect.Saved
	for _, f := range []struct {
		name string
		data []byte
		into any
	}{
		{"catalogue.json", catalogueJSON, &example.Catalogue},
		{"answers.json", answersJSON, &example.Records},
		{"bug-622.json", bug622JSON, &bug},
	} {
		if err := json.Unmarshal(f.data, f.into); err != nil {
			return nil, fmt.Errorf("%s: %w", f.name, err)
		}
	}
	return map[string]inspect.Saved{"example": example, "bug-622": bug}, nil
}
