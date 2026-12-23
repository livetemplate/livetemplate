package livetemplate

import (
	"io"
	"strings"
	"testing"
)

// TestComplexTemplate tests a complex real-world template
func TestComplexTemplate(t *testing.T) {
	template := `
<!DOCTYPE html>
<html>
<head><title>{{.Title}}</title></head>
<body>
	<header>
		<h1>{{.Title}}</h1>
		{{if .User}}
			<div class="user">
				Welcome, {{.User.Name}}
				{{if .User.Admin}}(Admin){{end}}
			</div>
		{{else}}
			<button>Login</button>
		{{end}}
	</header>

	{{if .ShowSidebar}}
	<aside>
		<h2>Menu</h2>
		{{range .MenuItems}}
			<a href="{{.URL}}">{{.Text}}</a>
		{{end}}
	</aside>
	{{end}}

	<main>
		{{range $i, $section := .Sections}}
		<section id="section-{{$i}}">
			<h2>{{$section.Title}}</h2>
			{{if $section.Items}}
				<ul>
				{{range $section.Items}}
					<li class="{{.Class}}">
						{{.Content}}
						{{if .Metadata}}
							<span class="meta">{{.Metadata}}</span>
						{{end}}
					</li>
				{{end}}
				</ul>
			{{else}}
				<p>No items</p>
			{{end}}
		</section>
		{{end}}
	</main>

	<footer>
		{{.Copyright}} | {{.Version}}
	</footer>
</body>
</html>`

	type User struct {
		Name  string
		Admin bool
	}

	type MenuItem struct {
		URL  string
		Text string
	}

	type SectionItem struct {
		Class    string
		Content  string
		Metadata string
	}

	type Section struct {
		Title string
		Items []SectionItem
	}

	type PageData struct {
		Title       string
		User        *User
		ShowSidebar bool
		MenuItems   []MenuItem
		Sections    []Section
		Copyright   string
		Version     string
	}

	// Create test data
	initialData := PageData{
		Title:       "Test Page",
		User:        nil,
		ShowSidebar: false,
		MenuItems:   []MenuItem{},
		Sections: []Section{
			{
				Title: "Empty Section",
				Items: []SectionItem{},
			},
		},
		Copyright: "© 2025",
		Version:   "1.0.0",
	}

	// Parse and generate initial tree
	tmpl := &Template{
		templateStr: template,
		wrapperID:   "test-wrapper",
	}

	if _, err := tmpl.Parse(tmpl.templateStr); err != nil {
		t.Fatalf("Failed to parse complex template: %v", err)
	}

	// Create updated data with many changes
	updatedData := PageData{
		Title: "Updated Page",
		User: &User{
			Name:  "Alice",
			Admin: true,
		},
		ShowSidebar: true,
		MenuItems: []MenuItem{
			{URL: "/home", Text: "Home"},
			{URL: "/about", Text: "About"},
		},
		Sections: []Section{
			{
				Title: "First Section",
				Items: []SectionItem{
					{Class: "important", Content: "Item 1", Metadata: "New"},
					{Class: "normal", Content: "Item 2", Metadata: ""},
				},
			},
			{
				Title: "Second Section",
				Items: []SectionItem{
					{Class: "highlight", Content: "Special", Metadata: "Featured"},
				},
			},
		},
		Copyright: "© 2025",
		Version:   "1.0.1",
	}

	update := updateJSON(t, tmpl, initialData, updatedData)
	for _, want := range []string{"Alice", "(Admin)", "/about", "First Section", "Special", "Featured", "1.0.1"} {
		if !strings.Contains(update, want) {
			t.Errorf("the update does not have %q:\n%s", want, update)
		}
	}
	if strings.Contains(update, "© 2025") {
		t.Errorf("the update sends the copyright line again:\n%s", update)
	}
}

// BenchmarkSpecificationCompliance benchmarks tree generation overhead
func BenchmarkSpecificationCompliance(b *testing.B) {
	template := `<div>{{.Count}}</div>`
	tmpl := &Template{
		templateStr: template,
	}
	_, _ = tmpl.Parse(tmpl.templateStr)

	page := tmpl.NewPage()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		data := struct{ Count int }{Count: i}
		_ = page.Update(io.Discard, data)
	}
}
