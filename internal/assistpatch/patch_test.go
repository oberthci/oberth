package assistpatch

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func put(t *testing.T, root, p string, b []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(filepath.Join(root, p)), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, p), b, 0644); err != nil {
		t.Fatal(err)
	}
}
func collectTest(t *testing.T, root string, s Snapshot) Capture {
	t.Helper()
	c, err := CollectSource(t.Context(), root, s, SourcePolicy{})
	if err != nil {
		t.Fatal(err)
	}
	return c
}
func TestAssistPatchPreHoldWritesExcluded(t *testing.T) {
	root := t.TempDir()
	put(t, root, "source", []byte("build wrote this\n"))
	put(t, root, "generated", []byte("generated before hold\n"))
	s, err := SnapshotRoot(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	put(t, root, "new", []byte("actual fix\n"))
	c := collectTest(t, root, s)
	if len(c.Changes) != 1 || c.Changes["new"].File.Deleted {
		t.Fatal("pre-hold writes leaked", c)
	}
	state, err := Empty().Fold(1, c, map[string]File{"source": {Data: []byte("C\n")}}, nil)
	if err != nil || len(state.Overlay) != 1 {
		t.Fatal(err, state)
	}
	put(t, root, "source", []byte("edited dirty preimage\n"))
	c = collectTest(t, root, s)
	if _, err = Empty().Fold(1, c, map[string]File{"source": {Data: []byte("C\n")}}, nil); err == nil {
		t.Fatal("dirty pre-hold overlap exported")
	}
	checkUndeliveredPreimage(t)
	// Ignore rules come from C, never from a changed .gitignore.
	c = Capture{Changes: map[string]Change{"build/a": {File: File{Data: []byte("generated")}}, ".env.example": {File: File{Data: []byte("example")}}}}
	state, err = Empty().Fold(2, c, nil, map[string][]byte{".gitignore": []byte("build/\n")})
	if err != nil || len(state.Overlay) != 1 || state.Overlay[".env.example"].Deleted {
		t.Fatal("C ignore rules or ordinary example edit lost", err, state)
	}
}
func TestAssistPatchBoundsAndBinary(t *testing.T) {
	for name, b := range map[string][]byte{"NUL": {0}, "UTF8": {255}, "file": bytes.Repeat([]byte{'x'}, MaxFile+1)} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			s, err := SnapshotRoot(t.Context(), root)
			if err != nil {
				t.Fatal(err)
			}
			put(t, root, "f", b)
			if _, err = CollectSource(t.Context(), root, s, SourcePolicy{}); err == nil {
				t.Fatal("invalid candidate accepted")
			}
		})
	}
	t.Run("count", checkCountBound)
	t.Run("total", checkTotalBound)
	t.Run("symlink", checkSymlinkBound)
	t.Run("oberth", checkOberthBound)
	t.Run("patch", func(t *testing.T) {
		a, b := map[string]File{}, map[string]File{}
		for i := 0; i < 3; i++ {
			p := fmt.Sprint(i)
			a[p] = File{Data: bytes.Repeat([]byte{'a'}, MaxFile)}
			b[p] = File{Data: bytes.Repeat([]byte{'b'}, MaxFile)}
		}
		if _, err := Diff(a, b); err == nil {
			t.Fatal("full patch bound removed")
		}
	})
}
func TestAssistPatchAppliesAtC(t *testing.T) {
	root := t.TempDir()
	base := map[string]File{"edit": {Data: []byte("old\n")}, "delete": {Data: []byte("gone\n")}, "exec": {Data: []byte("#!shell\n")}, "empty": {Data: []byte("filled")}}
	overlay := map[string]File{"edit": {Data: []byte("new without newline")}, "delete": {Deleted: true}, "exec": {Data: []byte("#!shell\n"), Exec: true}, "empty": {Data: []byte{}}, "added empty": {Data: []byte{}}, "ü.txt": {Data: []byte("UTF8 text\n")}}
	for p, f := range base {
		put(t, root, p, f.Data)
	}
	diff, err := Diff(base, overlay)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "git", "apply", "--check", "-")
	cmd.Dir = root
	cmd.Stdin = bytes.NewReader(diff)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("patch not applicable at C: %v %s\n%s", err, b, diff)
	}
	cmd = exec.CommandContext(t.Context(), "git", "apply", "-")
	cmd.Dir = root
	cmd.Stdin = bytes.NewReader(diff)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(b))
	}
	checkPatchedFiles(t, root, overlay)
	// Delivery's 0444 and an editor's 0644 are the same Git mode.
	root = t.TempDir()
	put(t, root, "f", []byte("unchanged"))
	if err := os.Chmod(filepath.Join(root, "f"), 0444); err != nil {
		t.Fatal(err)
	}
	s, err := SnapshotRoot(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(filepath.Join(root, "f"), 0644); err != nil {
		t.Fatal(err)
	}
	if c := collectTest(t, root, s); len(c.Changes) != 0 {
		t.Fatal("permission bits became a fix", c)
	}
}
func TestAssistMemoryBoundAndCollection(t *testing.T) {
	m := NewMemory()
	m.used = MemoryBytes - workBytes + 1
	if err := m.With(t.Context(), "refused", func(*State, bool) error { t.Fatal("over-cap work admitted"); return nil }); err == nil {
		t.Fatal("global memory cap removed")
	}
	m.used = 0
	if err := m.With(t.Context(), "run", func(s *State, _ bool) error { s.Overlay["f"] = File{Data: []byte("fix")}; return nil }); err != nil {
		t.Fatal(err)
	}
	if m.used == 0 {
		t.Fatal("map not charged")
	}
	m.Drop("run")
	if m.used != 0 || len(m.runs) != 0 {
		t.Fatal("collection retained map", m.used, len(m.runs))
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	m.runs["busy"] = &slot{gate: make(chan struct{}, 1)}
	m.runs["busy"].gate <- struct{}{}
	if m.With(canceled, "busy", func(*State, bool) error { return nil }) == nil {
		t.Fatal("canceled gate waited")
	}
}

func checkCountBound(t *testing.T) {
	root := t.TempDir()
	s := Snapshot{}
	for i := 0; i <= MaxFiles; i++ {
		put(t, root, fmt.Sprint(i), []byte("x"))
	}
	if _, err := CollectSource(t.Context(), root, s, SourcePolicy{}); err == nil {
		t.Fatal("candidate path bound removed")
	}
}

func checkTotalBound(t *testing.T) {
	root := t.TempDir()
	s := Snapshot{}
	for i := 0; i < 5; i++ {
		put(t, root, fmt.Sprint(i), bytes.Repeat([]byte{'x'}, MaxFile))
	}
	if _, err := CollectSource(t.Context(), root, s, SourcePolicy{}); err == nil {
		t.Fatal("total byte bound removed")
	}
}

func checkSymlinkBound(t *testing.T) {
	root := t.TempDir()
	if err := os.Symlink("outside", filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	if _, err := CollectSource(t.Context(), root, Snapshot{}, SourcePolicy{}); err == nil {
		t.Fatal("link exported")
	}
}

func checkOberthBound(t *testing.T) {
	root := t.TempDir()
	put(t, root, ".oberth/build.yaml", []byte("edit"))
	if _, err := CollectSource(t.Context(), root, Snapshot{}, SourcePolicy{}); err == nil || !strings.Contains(err.Error(), "patch includes .oberth files") {
		t.Fatal("configuration edit exported", err)
	}
}

func checkPatchedFiles(t *testing.T, root string, overlay map[string]File) {
	t.Helper()
	for p, f := range overlay {
		b, err := os.ReadFile(filepath.Join(root, p))
		if f.Deleted {
			if !os.IsNotExist(err) {
				t.Fatal("deletion lost", p, err)
			}
			continue
		}
		if err != nil || !bytes.Equal(b, f.Data) {
			t.Fatal("content lost", p, err)
		}
		info, err := os.Stat(filepath.Join(root, p))
		if err != nil || (info.Mode()&0111 != 0) != f.Exec {
			t.Fatal("mode lost", p, err)
		}
	}
}

func TestAssistPatchSourceExclusions(t *testing.T) {
	root := t.TempDir()
	s, err := SnapshotRoot(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	put(t, root, "cache/blob", []byte{0})
	put(t, root, "output", []byte{255})
	put(t, root, "fix", []byte("fix"))
	c, err := CollectSource(t.Context(), root, s, SourcePolicy{Ignores: map[string][]byte{".gitignore": []byte("cache/\n")}, Excludes: []string{"output"}})
	if err != nil || len(c.Changes) != 1 || c.Changes["fix"].File.Deleted {
		t.Fatal("outputs or ignored new files became candidates", c, err)
	}
}

func TestAssistPatchInventoryBound(t *testing.T) {
	root := t.TempDir()
	put(t, root, "f", []byte("x"))
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	inv := inventory{ctx: t.Context(), root: root, files: Snapshot{}, entries: MaxInventory + MaxFiles}
	if inv.visit(filepath.Join(root, "f"), entries[0], nil) == nil {
		t.Fatal("source inventory unbounded")
	}
}
func TestAssistPatchCombinedFileBound(t *testing.T) {
	s := Empty()
	for n := 0; n < 3; n++ {
		c := Capture{Changes: map[string]Change{}}
		for i := 0; i < 100; i++ {
			c.Changes[fmt.Sprintf("%d-%d", n, i)] = Change{File: File{Data: []byte("fix")}}
		}
		next, err := s.Fold(int64(n+1), c, nil, nil)
		if n < 2 {
			if err != nil {
				t.Fatal(err)
			}
			s = next
		} else if err == nil {
			t.Fatal("combined file count unbounded")
		}
	}
}
func TestAssistMemoryDeliveryPinned(t *testing.T) {
	m := NewMemory()
	s := Empty()
	s.Overlay["f"] = File{Data: []byte("fix")}
	release, err := m.Pin(s)
	if err != nil {
		t.Fatal(err)
	}
	if m.used != s.Size() {
		t.Fatal("in-flight delivery uncharged")
	}
	release()
	release()
	if m.used != 0 {
		t.Fatal("delivery memory retained or released twice")
	}
	m.used = MemoryBytes
	if _, err = m.Pin(s); err == nil {
		t.Fatal("delivery bypassed aggregate cap")
	}
}

func checkUndeliveredPreimage(t *testing.T) {
	t.Helper()
	// A dirty entry can coincidentally match a sibling's newer overlay. It still
	// was never delivered to this Pod and must not become an authorized preimage.
	base := map[string]File{"f": {Data: []byte("C")}}
	first, err := Empty().Fold(1, Capture{Changes: map[string]Change{"f": {Before: base["f"].Stamp(), File: File{Data: []byte("sibling")}}}}, base, nil)
	if err != nil {
		t.Fatal(err)
	}
	dirty := Capture{Changes: map[string]Change{"f": {Before: first.Overlay["f"].Stamp(), File: File{Data: []byte("dirty fix")}}}}
	if _, err = first.Fold(2, dirty, base, nil); err == nil {
		t.Fatal("undelivered pre-hold write authorized by newer sibling")
	}
}

func TestAssistMemoryRunBound(t *testing.T) {
	m := NewMemory()
	for i := 0; i < 256; i++ {
		m.runs[fmt.Sprint(i)] = &slot{gate: make(chan struct{}, 1)}
	}
	if err := m.With(t.Context(), "overflow", func(*State, bool) error { t.Fatal("run map slots unbounded"); return nil }); err == nil {
		t.Fatal("map slot bound absent")
	}
}

func TestAssistPatchEqualLengthSymlinkChange(t *testing.T) {
	root := t.TempDir()
	link := filepath.Join(root, "link")
	put(t, root, "one", []byte("equal contents\n"))
	put(t, root, "two", []byte("equal contents\n"))
	if err := os.Symlink("one", link); err != nil {
		t.Fatal(err)
	}
	before, err := SnapshotRoot(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink("two", link); err != nil {
		t.Fatal(err)
	}
	if c, err := CollectSource(t.Context(), root, before, SourcePolicy{}); err == nil || !strings.Contains(err.Error(), "patch file type unsupported") {
		t.Fatal("equal-length symlink replacement escaped refusal", c, err)
	}
}

func TestAssistPatchTrackedOutputsAndGeneratedFiles(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"outputs/edit", "outputs/delete", "outputs/generated"} {
		put(t, root, name, []byte("before hold\n"))
	}
	before, err := SnapshotRoot(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	put(t, root, "outputs/edit", []byte("source fix\n"))
	if err = os.Remove(filepath.Join(root, "outputs/delete")); err != nil {
		t.Fatal(err)
	}
	put(t, root, "outputs/generated", []byte{0, 255})
	put(t, root, "outputs/new", []byte{0, 255})
	capture, err := CollectSource(t.Context(), root, before, SourcePolicy{
		Tracked:  []string{"outputs/edit", "outputs/delete"},
		Ignores:  map[string][]byte{".gitignore": []byte("outputs/\n")},
		Excludes: []string{"outputs"},
	})
	if err != nil || len(capture.Changes) != 2 || string(capture.Changes["outputs/edit"].File.Data) != "source fix\n" || !capture.Changes["outputs/delete"].File.Deleted {
		t.Fatal("tracked source edit/deletion lost or generated outputs captured", capture, err)
	}
}
