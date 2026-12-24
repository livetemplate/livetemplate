package livetemplate

import (
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"maps"
	"os"

	"github.com/livetemplate/livetemplate/internal/discovery"
	"github.com/livetemplate/livetemplate/internal/parse"
)

// readPage reads the files of the page, or takes its text. caller is the Go file
// that called New.
func (c *Config) readPage(name, caller string) ([]parse.Source, error) {
	if c.TemplateFS != nil && len(c.TemplateFiles) > 0 {
		return nil, errors.New("WithParseFS cannot be used with WithParseFiles")
	}
	if c.TemplateText != nil {
		if c.TemplateFS != nil || len(c.TemplateFiles) > 0 {
			return nil, errors.New("WithParseText cannot be used with WithParseFiles or WithParseFS")
		}
		return []parse.Source{{Name: name, Text: *c.TemplateText}}, nil
	}
	if c.TemplateFS != nil {
		return readFS(c.TemplateFS, c.TemplateFSPatterns...)
	}
	files := c.TemplateFiles
	if len(files) == 0 {
		var err error
		if files, err = discovery.DiscoverTemplateFiles(c.TemplateBaseDir, caller, c.IgnoreTemplateDirs); err != nil {
			return nil, fmt.Errorf("template auto-discovery failed in %q: %w", c.TemplateBaseDir, err)
		}
		if len(files) == 0 {
			return nil, fmt.Errorf("no template files found in %q (ignored: %v)", c.TemplateBaseDir, c.IgnoreTemplateDirs)
		}
	}
	sources := make([]parse.Source, len(files))
	for i, file := range files {
		content, err := os.ReadFile(file)
		if err != nil {
			return nil, fmt.Errorf("failed to read file %s: %w", file, err)
		}
		sources[i] = parse.Source{Name: file, Text: string(content)}
	}
	return sources, nil
}

// readComponents reads the files of the component libraries, and adds their
// functions to funcs.
func (c *Config) readComponents(funcs template.FuncMap) ([]parse.Source, error) {
	var sources []parse.Source
	for _, set := range c.ComponentTemplates {
		if set == nil {
			continue
		}
		files, err := readFS(set.FS, set.Pattern)
		if err != nil {
			return nil, fmt.Errorf("component %q: %w", set.Namespace, err)
		}
		sources = append(sources, files...)
		maps.Copy(funcs, set.Funcs)
	}
	return sources, nil
}

func readFS(fsys fs.FS, patterns ...string) ([]parse.Source, error) {
	var sources []parse.Source
	for _, pattern := range patterns {
		matches, err := fs.Glob(fsys, pattern)
		if err != nil {
			return nil, fmt.Errorf("glob pattern %q: %w", pattern, err)
		}
		for _, match := range matches {
			content, err := fs.ReadFile(fsys, match)
			if err != nil {
				return nil, fmt.Errorf("failed to read %s: %w", match, err)
			}
			sources = append(sources, parse.Source{Name: match, Text: string(content)})
		}
	}
	if len(sources) == 0 {
		return nil, fmt.Errorf("no files match patterns: %q", patterns)
	}
	return sources, nil
}
