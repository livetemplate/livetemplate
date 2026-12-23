package discovery

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// TestDiscoverTemplateFiles verifies template file discovery
func TestDiscoverTemplateFiles(t *testing.T) {
	// Create a temporary directory with test files
	tmpDir := t.TempDir()

	// Create test template files
	testFiles := []string{
		"template1.tmpl",
		"template2.html",
		"template3.gotmpl",
		"notatemplate.txt", // Should be ignored
	}

	for _, name := range testFiles {
		f, err := os.Create(filepath.Join(tmpDir, name))
		if err != nil {
			t.Fatalf("Failed to create test file: %v", err)
		}
		if err := f.Close(); err != nil {
			t.Errorf("Failed to close test file: %v", err)
		}
	}

	// Test discovery
	files, err := DiscoverTemplateFiles(tmpDir, "", nil)
	if err != nil {
		t.Fatalf("DiscoverTemplateFiles failed: %v", err)
	}

	// Should find 3 template files (not the .txt file)
	if len(files) != 3 {
		t.Errorf("Expected 3 template files, got %d", len(files))
	}

	// Verify all are valid paths
	for _, f := range files {
		if !filepath.IsAbs(f) {
			t.Errorf("Expected absolute path, got: %s", f)
		}
	}
}

// TestDiscoverTemplateFiles_WithIgnoreDirs verifies directory ignoring
func TestDiscoverTemplateFiles_WithIgnoreDirs(t *testing.T) {
	tmpDir := t.TempDir()

	// Create directories
	nodeModules := filepath.Join(tmpDir, "node_modules")
	vendor := filepath.Join(tmpDir, "vendor")
	customIgnore := filepath.Join(tmpDir, "ignored")

	for _, dir := range []string{nodeModules, vendor, customIgnore} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatalf("Failed to create directory: %v", err)
		}
	}

	// Create template files in ignored directories
	for _, dir := range []string{nodeModules, vendor, customIgnore} {
		f, err := os.Create(filepath.Join(dir, "template.tmpl"))
		if err != nil {
			t.Fatalf("Failed to create test file: %v", err)
		}
		if err := f.Close(); err != nil {
			t.Errorf("Failed to close test file: %v", err)
		}
	}

	// Create a template in the root
	rootFile := filepath.Join(tmpDir, "root.tmpl")
	f, err := os.Create(rootFile)
	if err != nil {
		t.Fatalf("Failed to create root file: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Errorf("Failed to close root file: %v", err)
	}

	// Test discovery with custom ignore
	files, err := DiscoverTemplateFiles(tmpDir, "", []string{"ignored"})
	if err != nil {
		t.Fatalf("DiscoverTemplateFiles failed: %v", err)
	}

	// Should only find the root file (node_modules and vendor are always ignored)
	if len(files) != 1 {
		t.Errorf("Expected 1 template file, got %d: %v", len(files), files)
	}

	if len(files) > 0 && filepath.Base(files[0]) != "root.tmpl" {
		t.Errorf("Expected root.tmpl, got %s", files[0])
	}
}

// TestDiscoverTemplateFiles_EmptyDirectory verifies handling of empty directories
func TestDiscoverTemplateFiles_EmptyDirectory(t *testing.T) {
	tmpDir := t.TempDir()

	files, err := DiscoverTemplateFiles(tmpDir, "", nil)
	if err != nil {
		t.Fatalf("DiscoverTemplateFiles failed: %v", err)
	}

	if len(files) != 0 {
		t.Errorf("Expected 0 files in empty directory, got %d", len(files))
	}
}

// TestDiscoverTemplateFiles_NonexistentDirectory verifies error handling
func TestDiscoverTemplateFiles_NonexistentDirectory(t *testing.T) {
	_, err := DiscoverTemplateFiles("/nonexistent/path/that/does/not/exist", "", nil)
	if err == nil {
		t.Error("Expected error for nonexistent directory, got nil")
	}
}

// TestSearchOrder: without a base directory, the folder of the caller comes first,
// then ./templates, and the working directory only when there is no ./templates.
func TestSearchOrder(t *testing.T) {
	for _, tt := range []struct {
		name   string
		files  []string // in a new folder; the caller is in its folder app
		caller bool
		want   []string
	}{
		{"beside the caller", []string{"app/a.tmpl", "app/views/b.html", "templates/c.tmpl"}, true, []string{"app/a.tmpl", "app/views/b.html"}},
		{"no template beside the caller", []string{"app/main.txt", "templates/c.tmpl", "d.tmpl"}, true, []string{"templates/c.tmpl"}},
		{"the source is not on this machine", []string{"templates/c.tmpl"}, true, []string{"templates/c.tmpl"}},
		{"no caller", []string{"app/a.tmpl", "templates/c.tmpl"}, false, []string{"templates/c.tmpl"}},
		{"no caller and no ./templates", []string{"d.tmpl", "views/auth/e.tmpl"}, false, []string{"d.tmpl", "views/auth/e.tmpl"}},
		{"no template", []string{"app/main.txt"}, true, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Chdir(dir)
			for _, file := range tt.files {
				if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			caller := ""
			if tt.caller {
				caller = filepath.Join(dir, "app", "main.go")
			}
			got, err := DiscoverTemplateFiles("", caller, nil)
			if err != nil {
				t.Fatal(err)
			}
			for i, file := range got {
				if in, err := filepath.Rel(dir, file); err == nil {
					got[i] = in
				}
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("found %q, want %q", got, tt.want)
			}
		})
	}
}
