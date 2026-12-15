package argojob

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/assistpatch"
)

func TestAssistExportForbiddenPaths(t *testing.T) {
	for _, path := range []string{".oberth/config", "output/file", "cache/file", "pin/file", ".env.example"} {
		t.Run(path, func(t *testing.T) { checkPatchExportPath(t, path) })
	}
}
func checkPatchExportPath(t *testing.T, path string) {
	t.Helper()
	f := newPatchFixture(t)
	h, root := f.hold(t, "a", f.base, nil)
	owner := f.pods.owners["a"]
	owner.mu.Lock()
	env := owner.runtime.env
	owner.runtime.env = func(k string) string {
		if k == "OBERTH_HOLD_EXCLUDES" {
			return `["output","cache","pin"]`
		}
		return env(k)
	}
	owner.mu.Unlock()
	dest := filepath.Join(root, path)
	if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dest, []byte("synthetic-excluded-material"), 0644); err != nil {
		t.Fatal(err)
	}
	var c assistpatch.Capture
	err := f.e.patchRPC(t.Context(), h, "preview", &c)
	if strings.HasPrefix(path, ".oberth/") {
		if err == nil || !strings.Contains(err.Error(), "patch includes .oberth files") {
			t.Fatal("configuration exported", err)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	if path == ".env.example" {
		if string(c.Changes[path].File.Data) != "synthetic-excluded-material" {
			t.Fatal("example edit was excluded")
		}
		return
	}
	if _, included := c.Changes[path]; included {
		t.Fatal("excluded bytes exported", path)
	}
}
func TestAssistPatchModesAndTypes(t *testing.T) {
	for _, kind := range []string{"executable", "permissions", "symlink", "binary"} {
		t.Run(kind, func(t *testing.T) { checkPreviewFileType(t, kind) })
	}
}
func checkPreviewFileType(t *testing.T, kind string) {
	t.Helper()
	f := newPatchFixture(t)
	h, root := f.hold(t, "a", f.base, nil)
	setPreviewFileType(t, root, kind)
	var c assistpatch.Capture
	err := f.e.patchRPC(t.Context(), h, "preview", &c)
	switch kind {
	case "executable":
		if err != nil || !c.Changes["a"].File.Exec {
			t.Fatal("executable bit lost", c, err)
		}
	case "binary":
		if err != nil || !bytes.Equal(c.Changes["a"].File.Data, []byte{0}) {
			t.Fatal("binary preview changed", err)
		}
	case "permissions":
		if err != nil || len(c.Changes) != 0 {
			t.Fatal("non-executable mode collected", c, err)
		}
	default:
		if err == nil {
			t.Fatal("unsupported type exported", kind, c)
		}
	}
}

func setPreviewFileType(t *testing.T, root, kind string) {
	t.Helper()
	path := filepath.Join(root, "a")
	switch kind {
	case "executable":
		if err := os.Chmod(path, 0755); err != nil {
			t.Fatal(err)
		}
	case "permissions":
		if err := os.Chmod(path, 0600); err != nil {
			t.Fatal(err)
		}
	case "symlink":
		if err := os.Symlink(path, filepath.Join(root, "link")); err != nil {
			t.Fatal(err)
		}
	case "binary":
		if err := os.WriteFile(path, []byte{0}, 0644); err != nil {
			t.Fatal(err)
		}
	}
}
