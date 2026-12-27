// Command modcheck makes sure that each module of the repository obeys the rules in DETAILS.md:
//
//   - The module has the files LICENSE and README.md, and LICENSING.md names it.
//   - No package uses cgo.
//   - No package imports a different module of avsuite-go.
//
// Usage, from the repository root:
//
//	modcheck
package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/avsuite-go/imagelibs/tools/internal/workspace"
)

// organization is the start of the import paths that a module must not use, except its own.
const organization = "github.com/avsuite-go/"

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
