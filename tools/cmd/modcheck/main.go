// Command modcheck makes sure that each module of the repository obeys the rules in DETAILS.md:
//
//   - The module has the files LICENSE and README.md, and LICENSING.md names it.
//   - No package uses cgo.
//   - No package imports a different module of avsuite-go.
//   - All copies of a shared package are equal.
//
// Usage, from the repository root:
//
//	modcheck
package main

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"github.com/avsuite-go/imagelibs/tools/internal/workspace"
)

// organization is the start of the import paths that a module must not use, except its own.
const organization = "github.com/avsuite-go/"

// sharedPackages has the packages that more than one module contains. Modules cannot import each other.
var sharedPackages = []string{"internal/cmath"}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// run examines all modules and returns all errors that it finds.
func run() error {
	modules, err := workspace.Modules()
	if err != nil {
		return err
	}
	packages, err := workspace.Packages(modules)
	if err != nil {
		return err
	}
	overview, err := os.ReadFile("LICENSING.md")
	if err != nil {
		return err
	}
	var problems []error
	for _, m := range modules {
		problems = append(problems, checkFiles(m, string(overview))...)
	}
	for _, p := range packages {
		problems = append(problems, checkPackage(p)...)
	}
	for _, name := range sharedPackages {
		problems = append(problems, checkCopies(modules, name)...)
	}
	return errors.Join(problems...)
}

// checkFiles finds the documents that a module does not have.
//
// Parameters:
//   - m: the module.
//   - overview: the contents of LICENSING.md.
func checkFiles(m workspace.Module, overview string) []error {
	var problems []error
	for _, name := range []string{"LICENSE", "README.md"} {
		if _, err := os.Stat(filepath.Join(m.Dir, name)); err != nil {
			problems = append(problems, fmt.Errorf("%s: %w", m.Path, err))
		}
	}
	if link := "(" + filepath.Base(m.Dir) + "/LICENSE)"; !strings.Contains(overview, link) {
		problems = append(problems, fmt.Errorf("%s: LICENSING.md has no link to its licence", m.Path))
	}
	return problems
}

// checkPackage finds the imports that a package must not have.
//
// Parameters:
//   - p: the package.
func checkPackage(p workspace.Package) []error {
	var problems []error
	if len(p.CgoFiles) > 0 {
		problems = append(problems, fmt.Errorf("%s: cgo is not permitted: %v", p.ImportPath, p.CgoFiles))
	}
	for _, path := range p.AllImports() {
		own := path == p.Module.Path || strings.HasPrefix(path, p.Module.Path+"/")
		if path == "C" || strings.HasPrefix(path, organization) && !own {
			problems = append(problems, fmt.Errorf("%s: the import of %q is not permitted", p.ImportPath, path))
		}
	}
	return problems
}

// checkCopies finds the files of a shared package that are not the same in all modules. It ignores tests.
//
// Parameters:
//   - modules: all modules. A module does not have to contain the package.
//   - name: the directory of the package in a module.
func checkCopies(modules []workspace.Module, name string) []error {
	var problems []error
	var first string
	files := map[string][]byte{}
	for _, m := range modules {
		dir := filepath.Join(m.Dir, name)
		paths, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			return []error{err}
		}
		copied := map[string][]byte{}
		for _, path := range paths {
			if strings.HasSuffix(path, "_test.go") {
				continue
			}
			contents, err := os.ReadFile(path)
			if err != nil {
				return []error{err}
			}
			copied[filepath.Base(path)] = contents
		}
		switch {
		case len(copied) == 0:
		case first == "":
			first, files = dir, copied
		case !maps.EqualFunc(files, copied, bytes.Equal):
			problems = append(problems, fmt.Errorf("%s and %s must have the same files", first, dir))
		}
	}
	return problems
}
