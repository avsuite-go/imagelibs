// Package oracletest runs the C version of WebP, so that tests can compare the port with it.
package oracletest

import (
	"bytes"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// envReference is the environment variable with the directory of all C libraries.
const envReference = "IMAGELIBS_REFERENCE"

// Run sends requests to the C library and returns its answers. It skips the test if there is no C library.
//
// Parameters:
//   - t: the current test.
//   - command: the command of the program. reference/oracle.c describes the commands.
//   - requests: the data of each request.
func Run(t testing.TB, command string, requests [][]byte) [][]byte {
	t.Helper()
	root := os.Getenv(envReference)
	if root == "" {
		t.Skip(envReference + " is not set. Run \"make test-reference M=webp\".")
	}
	var stdin, messages bytes.Buffer
	for _, r := range requests {
		stdin.Write(binary.NativeEndian.AppendUint32(nil, uint32(len(r))))
		stdin.Write(r)
	}
	c := exec.Command(filepath.Join(root, "webp", "bin", "oracle"), command)
	c.Stdin, c.Stderr = &stdin, &messages
	out, err := c.Output()
	if err != nil {
		t.Fatalf("oracle %s: %v: %s", command, err, messages.String())
	}
	answers := make([][]byte, len(requests))
	for i := range answers {
		if len(out) < 4 || len(out)-4 < int(binary.NativeEndian.Uint32(out)) {
			t.Fatalf("oracle %s: the answer %d is not complete", command, i)
		}
		n := 4 + int(binary.NativeEndian.Uint32(out))
		answers[i], out = out[4:n:n], out[n:]
	}
	return answers
}
