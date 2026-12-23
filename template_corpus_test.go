package livetemplate

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"maps"
	"math/rand"
	"path"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
	"text/template/parse"

	"github.com/livetemplate/livetemplate/internal/context"
	"github.com/livetemplate/livetemplate/internal/fuzz/generators"
)

// The templates are copies from the lvt and docs repositories. A line of
// pages.txt is the files of one page. The files in components are the component
// templates of lvt, which each page can call. Each file has the extra ending
// .txt, because New finds each .tmpl file under this folder. In the components,
// {{or $c.IsOpen .ID}} stands for the method call {{$c.IsOpen .ID}}, because made
// data has no methods.
//
//go:embed all:testdata/templates
var corpusFiles embed.FS

// corpusFuncs has the functions of the components of lvt. They take any value,
// because the test makes the data from the names in a template.
func corpusFuncs() template.FuncMap {
	funcs := template.FuncMap{}
	for _, name := range []string{
		"sub", "mod", "colAlign", "colID", "colLabel", "colSortable", "colWidth", "dtAllSelected", "dtEndIndex",
		"dtHasNext", "dtHasPrev", "dtID", "dtIsEmpty", "dtPageRows", "dtPageSize", "dtStartIndex", "dtTotalRows",
		"dtVisibleColumns", "getCellValue", "getRowID", "isRowDisabled", "isRowSelected", "isSortedAsc", "isSortedDesc",
	} {
		funcs[name] = func(args ...any) any { return args[0] }
	}
	return funcs
}

const componentPattern = "testdata/templates/components/*/*.tmpl.txt"

// corpusPage is one page: its files, in the order that New reads them.
type corpusPage struct {
	name  string
	files []string
	text  fstest.MapFS
}

func corpusPages(t *testing.T, components *template.Template) []corpusPage {
	t.Helper()
	list, err := corpusFiles.ReadFile("testdata/templates/pages.txt")
	if err != nil {
		t.Fatal(err)
	}
	var pages []corpusPage
	for line := range strings.Lines(string(list)) {
		page := corpusPage{name: strings.TrimSpace(line), text: fstest.MapFS{}}
		for _, name := range strings.Fields(line) {
			b, err := corpusFiles.ReadFile("testdata/templates/" + name + ".txt")
			if err != nil {
				t.Fatal(err)
			}
			page.files = append(page.files, path.Base(name))
			page.text[path.Base(name)] = &fstest.MapFile{Data: b}
		}
		pages = append(pages, page)
	}
	for _, c := range components.Templates() {
		if strings.HasPrefix(c.Name(), "lvt:") {
			call := &fstest.MapFile{Data: fmt.Appendf(nil, `{{template %q .}}`, c.Name())}
			pages = append(pages, corpusPage{c.Name(), []string{"page.tmpl"}, fstest.MapFS{"page.tmpl": call}})
		}
	}
	return pages
}

var firstDefine = regexp.MustCompile(`{{-?\s*define\s+"([^"]+)"`)

// goSet is the page as html/template alone parses it. The page of a file that
// has only {{define}} blocks is the first of them.
func (p corpusPage) goSet(components *template.Template, funcs template.FuncMap) (*template.Template, error) {
	set, err := template.Must(components.Clone()).New(p.files[0]).Funcs(funcs).ParseFS(p.text, p.files...)
	if err != nil || !parse.IsEmptyTree(set.Tree.Root) {
		return set, err
	}
	first := firstDefine.FindSubmatch(p.text[p.files[0]].Data)
	if first == nil {
		return nil, errors.New("the page is empty")
	}
	return set.Lookup(string(first[1])), nil
}

var bodyTag = regexp.MustCompile(`<body[^>]*>`)

// sameLive says that html is the live part of a page: the body, or the whole
// page when it has no body. Scripts at the end of the body are not live.
func sameLive(page, html string) bool {
	if body := bodyTag.FindStringIndex(page); body != nil {
		page = page[body[1]:]
	}
	rest, ok := strings.CutPrefix(strings.TrimSpace(page), strings.TrimSpace(html))
	rest = strings.TrimSpace(rest)
	return ok && (rest == "" || strings.HasPrefix(rest, "<script") || strings.HasPrefix(rest, "</body>"))
}

// corpusToday has the pages that the engine fails now, and why.
var corpusToday = map[string]string{
	"lvt/generated/single/comments.tmpl": "a file with only {{define}} shows a random template",
	"lvt:breadcrumbs:default:v1":         "updates do not get the functions of a component",
	"lvt:datatable:default:v1":           "updates do not get the functions of a component",
	"lvt:timeline:default:v1":            "updates do not get the functions of a component",
}

// TestTemplateCorpus runs the templates of real apps. The first tree must have
// the HTML of the live part of the page that html/template makes from the same
// data.
func TestTemplateCorpus(t *testing.T) {
	logs := captureLogs(t)
	files, err := fs.Glob(corpusFiles, componentPattern)
	if err != nil || len(files) != 43 {
		t.Fatalf("%d component files, want 43: %v", len(files), err)
	}
	components := template.Must(template.New("").Funcs(corpusFuncs()).ParseFS(corpusFiles, componentPattern))
	for _, page := range corpusPages(t, components) {
		t.Run(strings.ReplaceAll(page.name, "/", "_"), func(t *testing.T) {
			logs.Reset()
			err := page.firstTrees(components)
			if err == nil && strings.Contains(logs.String(), "falling back") {
				err = errors.New("the engine cannot build it, so the HTML fallback made the tree")
			}
			switch why := corpusToday[page.name]; {
			case err != nil && why == "":
				t.Error(err)
			case err == nil && why != "":
				t.Errorf("passes now, so remove its mark: %s", why)
			}
		})
	}
}

// firstTrees compares the first trees for 12 values of made data.
func (p corpusPage) firstTrees(components *template.Template) error {
	const runs = 12
	// No file defines a template with this name.
	tmpl, err := New("corpus", WithParseFS(p.text, p.files...),
		WithComponentTemplates(&TemplateSet{FS: corpusFiles, Pattern: componentPattern, Funcs: corpusFuncs()}))
	if err != nil {
		return err
	}
	set, err := p.goSet(components, tmpl.funcs)
	if err != nil {
		return err
	}
	shape := generators.ShapeOf(set)
	ran := 0
	for seed := range int64(runs) {
		data := shape.Make(rand.New(rand.NewSource(seed)), seed < 2)
		messages := map[string]string{}
		if seed%2 == 1 {
			messages = map[string]string{"name": "bad <x>", "title": "bad", "_general": "g&g"}
		}
		goData := map[string]any{"lvt": context.NewTemplateContext(messages, false)}
		maps.Copy(goData, data)
		var want strings.Builder
		wantErr := set.Execute(&want, goData)
		clone, err := tmpl.Clone()
		if err != nil {
			return err
		}
		var got bytes.Buffer
		err = clone.ExecuteUpdates(&got, data, messages)
		if (wantErr == nil) != (err == nil) {
			return fmt.Errorf("data %s\nhtml/template: %v\nthe tree: %v", mustJSON(data), wantErr, err)
		}
		if err != nil {
			continue
		}
		ran++
		html, err := treeHTML(got.Bytes())
		if err != nil {
			return err
		}
		if !sameLive(want.String(), html) {
			return fmt.Errorf("data %s\nhtml/template: %s\nthe tree:      %s", mustJSON(data), want.String(), html)
		}
	}
	if ran < runs/2 {
		return fmt.Errorf("only %d of %d values of made data make this page", ran, runs)
	}
	return nil
}
