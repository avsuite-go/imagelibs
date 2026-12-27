package main

import (
	"slices"
	"testing"

	"github.com/avsuite-go/imagelibs/tools/internal/workspace"
)

// TestAffected checks which packages are selected for each type of change.
func TestAffected(t *testing.T) {
	webp := workspace.Module{Path: "webp", Dir: "/r/webp"}
	lcms := workspace.Module{Path: "lcms", Dir: "/r/lcms"}
	// "webp" imports "webp/dsp", and only the tests of "webp/mux" import "webp".
	packages := []workspace.Package{
		{Dir: "/r/webp", ImportPath: "webp", Module: webp, Imports: []string{"webp/dsp"}},
		{Dir: "/r/webp/dsp", ImportPath: "webp/dsp", Module: webp},
		{Dir: "/r/webp/mux", ImportPath: "webp/mux", Module: webp, XTestImports: []string{"webp"}},
		{Dir: "/r/webp/yuv", ImportPath: "webp/yuv", Module: webp},
		{Dir: "/r/lcms", ImportPath: "lcms", Module: lcms},
	}
	allWebP := []string{"webp", "webp/dsp", "webp/mux", "webp/yuv"}
	tests := []struct {
		name, file string
		want       []string
	}{
		{"document", "webp/README.md", nil},
		{"code", "webp/dsp/dsp.go", []string{"webp", "webp/dsp", "webp/mux"}},
		{"test", "webp/dsp/dsp_test.go", []string{"webp/dsp"}},
		{"test data", "webp/dsp/testdata/a.webp", []string{"webp/dsp"}},
		{"module file", "webp/go.mod", allWebP},
		{"C library", "webp/reference.sh", allWebP},
		{"C program", "webp/reference/program.c", allWebP},
		{"other module", "lcms/cms.go", []string{"lcms"}},
		{"workflow", ".github/workflows/main.yml", append(slices.Clone(allWebP), "lcms")},
		{"no module", "Makefile", nil},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var got []string
			for _, p := range affected([]workspace.Module{webp, lcms}, packages, "/r", []string{test.file}) {
				got = append(got, p.ImportPath)
			}
			if !slices.Equal(got, test.want) {
				t.Errorf("got %v, want %v", got, test.want)
			}
		})
	}
}

// TestChangesVersion checks that a new module does not select all packages, but a new Go version does.
func TestChangesVersion(t *testing.T) {
	if changesVersion("--- a/go.work\n+++ b/go.work\n@@ -5 +5,2 @@\n+\t./webp\n") {
		t.Error("a new module must not count as a new version")
	}
	if !changesVersion("-go 1.27.4\n+go 1.27.5\n") {
		t.Error("a new Go version must count")
	}
}
