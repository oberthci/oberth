package assistpatch

import (
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestInventoryWalkKeepsOrderingAndSkipsLinks(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"z/leaf", "a", "skip/ignored", "b/leaf"} {
		put(t, root, name, []byte("text"))
	}
	if err := os.Symlink("z", filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	var want, got []string
	visitor := func(paths *[]string) fs.WalkDirFunc {
		return func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			*paths = append(*paths, path)
			if entry.Name() == "skip" {
				return filepath.SkipDir
			}
			return nil
		}
	}
	if err := filepath.WalkDir(root, visitor(&want)); err != nil {
		t.Fatal(err)
	}
	if err := walkInventory(t.Context(), root, 8, visitor(&got)); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatal("inventory ordering or skipped subtree changed", got, want)
	}
}

func TestInventoryEnumerationLimitPrecedesChildReads(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"a", "b", "c", "d", "e"} {
		put(t, root, name, nil)
	}
	for _, limit := range []int{4, 5} {
		visited := 0
		err := walkInventory(t.Context(), root, limit, func(string, fs.DirEntry, error) error {
			visited++
			return nil
		})
		if limit == 4 {
			if err == nil || publicerr.Classify(err).Reason() != "assist inventory too large" || visited != 1 {
				t.Fatal("oversized directory reached child reads", visited, err)
			}
		} else if err != nil || visited != 6 {
			t.Fatal("directory at its bound was refused", visited, err)
		}
	}
}
