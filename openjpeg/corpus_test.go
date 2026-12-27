// Use of this source code is governed by the BSD license in the LICENSE file.

package openjpeg

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// TestCorpus compares the decoder with the C library for all files in a directory. The
// environment variable OPENJPEG_CORPUS gives the directory. Refer to DETAILS.md.
func TestCorpus(t *testing.T) {
	dir := os.Getenv("OPENJPEG_CORPUS")
	if dir == "" {
		t.Skip("OPENJPEG_CORPUS is empty")
	}
	c := startOracle(t)
	extensions := []string{".j2k", ".j2c", ".jp2", ".jph", ".jhc", ".jpc", ".jpx", ".jpf"}
	err := filepath.WalkDir(dir, func(path string, e fs.DirEntry, err error) error {
		if err != nil || !slices.Contains(extensions, filepath.Ext(path)) {
			return err
		}
		t.Run(path[len(dir):], func(t *testing.T) {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			want, ok := c.decode(data, "")
			got, err := Decode(data)
			switch {
			case !ok && err == nil:
				t.Log("only the C library reports an error")
			case !ok:
				t.Log("the two decoders report an error: ", err)
			case err != nil:
				t.Errorf("only this decoder reports an error: %v", err)
			default:
				compareImages(t, got, want)
			}
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
