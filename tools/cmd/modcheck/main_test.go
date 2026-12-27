package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/avsuite-go/imagelibs/tools/internal/workspace"
)

// TestCheckPackage checks which imports are permitted.
func TestCheckPackage(t *testing.T) {
	module := workspace.Module{Path: "github.com/avsuite-go/imagelibs/webp"}
	tests := []struct {
		name  string
		p     workspace.Package
		count int
	}{
		{"own package", workspace.Package{Module: module, Imports: []string{"io", module.Path + "/internal/dsp"}}, 0},
		{"other module", workspace.Package{Module: module, Imports: []string{"github.com/avsuite-go/imagelibs/lcms"}}, 1},
		{"similar name", workspace.Package{Module: module, Imports: []string{module.Path + "x"}}, 1},
		{"other project", workspace.Package{Module: module, XTestImports: []string{"github.com/avsuite-go/ffmpeg/avutil"}}, 1},
		{"cgo", workspace.Package{Module: module, CgoFiles: []string{"a.go"}}, 1},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := checkPackage(test.p); len(got) != test.count {
				t.Errorf("got %v, want %d problems", got, test.count)
			}
		})
	}
}

// TestCheckCopies compares the copies of a shared package.
func TestCheckCopies(t *testing.T) {
	// write makes a module with the files of the package.
	write := func(files map[string]string) workspace.Module {
		m := workspace.Module{Dir: t.TempDir()}
		if err := os.Mkdir(filepath.Join(m.Dir, "shared"), 0o755); err != nil {
			t.Fatal(err)
		}
		for name, contents := range files {
			if err := os.WriteFile(filepath.Join(m.Dir, "shared", name), []byte(contents), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return m
	}
	original := write(map[string]string{"a.go": "1", "a_test.go": "1"})
	for _, test := range []struct {
		name  string
		files map[string]string
		count int
	}{
		{"no package", nil, 0},
		{"same files", map[string]string{"a.go": "1"}, 0},
		{"other contents", map[string]string{"a.go": "2"}, 1},
		{"more files", map[string]string{"a.go": "1", "b.go": "1"}, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := checkCopies([]workspace.Module{original, write(test.files)}, "shared"); len(got) != test.count {
				t.Errorf("got %v, want %d problems", got, test.count)
			}
		})
	}
}
