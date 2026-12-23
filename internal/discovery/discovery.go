package discovery

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// ignoredTemplateDirs lists directories we skip during auto-discovery to avoid vendor assets.
var ignoredTemplateDirs = map[string]struct{}{
	"node_modules": {},
	"vendor":       {},
	".git":         {},
	// Uploaded files, never templates, and a tree that is written and removed
	// while the app runs — so skipping it also keeps discovery out of the way of
	// the churn walkErrAction tolerates. A complement rather than the fix: the
	// upload directory is configurable, so only walkErrAction covers the general
	// case. Note this shadows a real template directory literally named
	// .uploads, which is why the general fix carries the weight.
	".uploads": {},
}

// walkErrAction decides what a WalkDir error means for template discovery.
//
// A path disappearing mid-walk is not a discovery failure: anything may be
// writing and removing directories under the tree while it is searched, and
// aborting the walk over one of them fails template construction outright.
//
// The root is the exception — WalkDir reports a missing root through this same
// callback, and that means the caller asked to search a directory that does not
// exist, which is worth surfacing rather than reporting as "no templates found".
// Errors that are not ErrNotExist, a permissions problem say, always surface
// too, so tolerance widens to the concurrent-removal case and nothing else.
func walkErrAction(root, path string, d fs.DirEntry, err error) error {
	if !errors.Is(err, fs.ErrNotExist) || path == root {
		return err
	}
	// SkipDir on a non-directory would skip the rest of the containing
	// directory, silently dropping sibling templates, so it is only correct for
	// a directory. The non-directory path is defensive: WalkDir currently pairs
	// a non-nil error only with a directory entry or with a nil entry at the
	// root, so nothing reaches it today.
	if d != nil && d.IsDir() {
		return fs.SkipDir
	}
	return nil
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// DiscoverTemplateFiles searches for template files in baseDir and its subdirectories.
// If baseDir is empty, it searches the directory of caller, the Go file that asks for
// the template. If there are no templates, or the directory is not on this machine, it
// tries ./templates, or . without that one.
func DiscoverTemplateFiles(baseDir, caller string, customIgnoreDirs []string) ([]string, error) {
	autoDetected := baseDir == ""
	fallbackDir := "."
	if autoDetected {
		if isDir("./templates") {
			fallbackDir = "./templates"
		}
		baseDir = fallbackDir
		if dir := filepath.Dir(caller); caller != "" && isDir(dir) {
			baseDir = dir
		}
	}

	// Helper function to search for templates in a given directory
	searchDir := func(dir string) ([]string, error) {
		var files []string

		// Build combined ignore map (default + custom)
		ignoreMap := make(map[string]struct{}, len(ignoredTemplateDirs)+len(customIgnoreDirs))
		for k, v := range ignoredTemplateDirs {
			ignoreMap[k] = v
		}
		for _, d := range customIgnoreDirs {
			ignoreMap[d] = struct{}{}
		}

		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return walkErrAction(dir, path, d, err)
			}

			if d.IsDir() {
				if _, skip := ignoreMap[d.Name()]; skip {
					return fs.SkipDir
				}
				return nil
			}

			ext := filepath.Ext(path)
			if ext == ".tmpl" || ext == ".html" || ext == ".gotmpl" {
				files = append(files, path)
			}
			return nil
		})

		return files, err
	}

	// Try searching in the determined directory
	files, err := searchDir(baseDir)
	if err != nil {
		return nil, err
	}

	if autoDetected && len(files) == 0 && fallbackDir != baseDir {
		if fallbackFiles, err := searchDir(fallbackDir); err == nil {
			return fallbackFiles, nil
		}
	}

	return files, nil
}
