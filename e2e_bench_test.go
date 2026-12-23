package livetemplate

import (
	"bytes"
	"fmt"
	"testing"
)

// The *_UpdateOnly benchmarks in this file measure the render+diff
// primitive (Page.Update) in isolation: no dispatch, no controller,
// no WebSocket, no serialization to a connection. They were previously named
// BenchmarkE2E*, which overstated their coverage; the honest end-to-end
// variants driving the full composite pipeline live in composite_bench_test.go.

type Activity struct {
	Action string
	Data   map[string]interface{}
}

func updateJourney(page *Page, activities []Activity) error {
	var buf bytes.Buffer
	for _, activity := range activities {
		buf.Reset()
		err := page.Update(&buf, activity.Data)
		if err != nil {
			return err
		}
	}
	return nil
}

func BenchmarkUserJourney_UpdateOnly(b *testing.B) {
	tmpl := Must(New("counter"))
	_, err := tmpl.Parse(`<div><button>{{.Count}}</button></div>`)
	if err != nil {
		b.Fatal(err)
	}

	activities := make([]Activity, 100)
	for i := 0; i < 100; i++ {
		activities[i] = Activity{
			Action: "increment",
			Data:   map[string]interface{}{"Count": i},
		}
	}

	var buf bytes.Buffer
	page := tmpl.NewPage()
	if err := page.Update(&buf, map[string]interface{}{"Count": 0}); err != nil {
		b.Fatalf("Update failed: %v", err)
	}

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		err := updateJourney(page, activities)
		if err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkTodoApp_UpdateOnly(b *testing.B) {
	tmpl := Must(New("todos"))
	_, err := tmpl.Parse(`<ul>{{range .Items}}<li>{{.Text}}</li>{{end}}</ul>`)
	if err != nil {
		b.Fatal(err)
	}

	initialData := map[string]interface{}{
		"Items": []map[string]interface{}{},
	}
	var buf bytes.Buffer
	page := tmpl.NewPage()
	if err := page.Update(&buf, initialData); err != nil {
		b.Fatalf("Update failed: %v", err)
	}

	activities := []Activity{
		{Action: "add", Data: map[string]interface{}{
			"Items": []map[string]interface{}{
				{"Text": "Todo 1"},
			},
		}},
		{Action: "add", Data: map[string]interface{}{
			"Items": []map[string]interface{}{
				{"Text": "Todo 1"},
				{"Text": "Todo 2"},
			},
		}},
		{Action: "add", Data: map[string]interface{}{
			"Items": []map[string]interface{}{
				{"Text": "Todo 1"},
				{"Text": "Todo 2"},
				{"Text": "Todo 3"},
			},
		}},
	}

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		err := updateJourney(page, activities)
		if err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRangeOperations_UpdateOnly(b *testing.B) {
	tmpl := Must(New("list"))
	_, err := tmpl.Parse(`<ul>{{range .Items}}<li>{{.}}</li>{{end}}</ul>`)
	if err != nil {
		b.Fatal(err)
	}

	baseItems := []string{"a", "b", "c"}
	var buf bytes.Buffer
	page := tmpl.NewPage()
	if err := page.Update(&buf, map[string]interface{}{"Items": baseItems}); err != nil {
		b.Fatalf("Update failed: %v", err)
	}

	b.Run("add-items", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			buf.Reset()
			newItems := append(baseItems, "d", "e")
			err := page.Update(&buf, map[string]interface{}{"Items": newItems})
			if err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("remove-items", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			buf.Reset()
			newItems := baseItems[:2]
			err := page.Update(&buf, map[string]interface{}{"Items": newItems})
			if err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("reorder-items", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			buf.Reset()
			reordered := []string{"c", "a", "b"}
			err := page.Update(&buf, map[string]interface{}{"Items": reordered})
			if err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("update-items", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			buf.Reset()
			updated := []string{"x", "y", "z"}
			err := page.Update(&buf, map[string]interface{}{"Items": updated})
			if err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkMultipleSessions_UpdateOnly(b *testing.B) {
	template := `<div>{{.Count}}</div>`

	sessions := []int{1, 10, 100}

	for _, sessionCount := range sessions {
		b.Run(fmt.Sprintf("sessions-%d", sessionCount), func(b *testing.B) {
			pages := make([]*Page, sessionCount)
			buffers := make([]bytes.Buffer, sessionCount)
			for i := 0; i < sessionCount; i++ {
				tmpl := Must(New("session"))
				if _, err := tmpl.Parse(template); err != nil {
					b.Fatal(err)
				}
				page := tmpl.NewPage()
				if err := page.Update(&buffers[i], map[string]interface{}{"Count": 0}); err != nil {
					b.Fatal(err)
				}
				pages[i] = page
			}

			b.ResetTimer()
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				for j, page := range pages {
					buffers[j].Reset()
					err := page.Update(&buffers[j], map[string]interface{}{"Count": i})
					if err != nil {
						b.Fatal(err)
					}
				}
			}
		})
	}
}
