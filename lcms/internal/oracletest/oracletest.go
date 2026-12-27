// Package oracletest runs the C version of Little CMS, so that tests can compare the port with it.
package oracletest

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// envReference is the environment variable with the directory of all C libraries.
const envReference = "IMAGELIBS_REFERENCE"

// programPath returns the path of a reference program, or "" if there is none.
//
// Parameters:
//   - name: the name of the program, "oracle" or "sweep".
func programPath(name string) string {
	root := os.Getenv(envReference)
	if root == "" {
		return ""
	}
	return filepath.Join(root, "lcms", "bin", name)
}

// Available reports whether the tests can use the C library.
func Available() bool { return programPath("oracle") != "" }

// Skip skips t when the tests cannot use the C library.
func Skip(t *testing.T) {
	t.Helper()
	if !Available() {
		t.Skip(envReference + " is not set. Run \"make test-reference M=lcms\".")
	}
}

// Run runs a function of the C library with the program oracle, and returns its standard output.
//
// Parameters:
//   - cmd: the subcommand.
//   - args: the arguments of the subcommand.
//   - stdin: the standard input.
func Run(cmd string, args []string, stdin []byte) ([]byte, error) {
	return runProgram("oracle", append([]string{cmd}, args...), stdin)
}

// Sweep runs the program sweep, and returns its standard output.
//
// Parameters:
//   - transforms: the list of the transforms. reference/sweep.c describes the format.
func Sweep(transforms []byte) ([]byte, error) { return runProgram("sweep", nil, transforms) }

// runProgram runs a reference program. An error contains the messages of the program.
//
// Parameters:
//   - name: the name of the program.
//   - args: the arguments.
//   - stdin: the standard input.
func runProgram(name string, args []string, stdin []byte) ([]byte, error) {
	program := programPath(name)
	if program == "" {
		return nil, errors.New(envReference + " is not set")
	}
	c := exec.Command(program, args...)
	c.Stdin = bytes.NewReader(stdin)
	var out, messages bytes.Buffer
	c.Stdout = &out
	c.Stderr = &messages
	if err := c.Run(); err != nil {
		return nil, fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(messages.String()))
	}
	return out.Bytes(), nil
}

// Want returns the expected bytes of a comparison. It skips the test if there is no C library.
//
// Parameters:
//   - t: the current test.
//   - gen: a function that gets the bytes from the C library.
func Want(t *testing.T, gen func(t *testing.T) []byte) []byte {
	t.Helper()
	Skip(t)
	return gen(t)
}
