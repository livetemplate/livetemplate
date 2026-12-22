package exampleapp

import (
	_ "embed"
	"encoding/json"
	"fmt"

	"github.com/livetemplate/livetemplate/inspect"
)

// shownTemplate is the part of Template from <h1> to </ul>, with a line for
// each element.
const shownTemplate = `<h1>{{.Title}}</h1>
<p>{{len .Todos}} to do</p>
<ul>
  {{range .Todos}}
  <li data-key="{{.ID}}" data-id="{{.ID}}" lvt-on:click="toggle">{{.Text}}{{if .Done}} (done){{end}}</li>
  {{else}}
  <li class="empty">Nothing to do</li>
  {{end}}
</ul>`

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
	var bug inspect.Saved
	example := inspect.Saved{Catalogue: inspect.Catalogue{Template: shownTemplate, Stages: inspect.Stages()}}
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
