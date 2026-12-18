package assistpatch

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRevertSubmittedRestoresPreimagesAndCreatedDirectories(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("C a\n"), 0640); err != nil {
		t.Fatal(err)
	}
	c := Capture{Changes: map[string]Change{
		"a":         {Before: File{Data: []byte("C a\n")}.Stamp(), File: File{Data: []byte("fixed\n")}},
		"new/dir/b": {Before: Stamp{}, File: File{Data: []byte("added\n")}},
	}}
	handle := submittedTestRoot(t, root)
	undo, err := SubmittedUndo(t.Context(), handle, c)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = ApplySubmitted(t.Context(), handle, c); err != nil {
		t.Fatal(err)
	}
	if err = RevertSubmitted(t.Context(), handle, undo); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(root, "a"))
	info, statErr := os.Stat(filepath.Join(root, "a"))
	if err != nil || statErr != nil || string(b) != "C a\n" || info.Mode().Perm() != 0640 {
		t.Fatal("preimage not restored", string(b), err, statErr)
	}
	if _, err = os.Lstat(filepath.Join(root, "new")); !os.IsNotExist(err) {
		t.Fatal("created directory remained", err)
	}
}

func TestRevertSubmittedKeepsLaterEdits(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("C a\n"), 0644); err != nil {
		t.Fatal(err)
	}
	c := Capture{Changes: map[string]Change{"a": {Before: File{Data: []byte("C a\n")}.Stamp(), File: File{Data: []byte("fixed\n")}}}}
	handle := submittedTestRoot(t, root)
	undo, err := SubmittedUndo(t.Context(), handle, c)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = ApplySubmitted(t.Context(), handle, c); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "a"), []byte("later edit\n"), 0644); err != nil {
		t.Fatal(err)
	}
	err = RevertSubmitted(t.Context(), handle, undo)
	b, readErr := os.ReadFile(filepath.Join(root, "a"))
	if err == nil || readErr != nil || string(b) != "later edit\n" {
		t.Fatal("revert replaced a later edit", err, string(b), readErr)
	}
}

func TestSubmittedUndoRefusesUnexpectedPreimage(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("local edit\n"), 0644); err != nil {
		t.Fatal(err)
	}
	c := Capture{Changes: map[string]Change{"a": {Before: File{Data: []byte("C a\n")}.Stamp(), File: File{Data: []byte("fixed\n")}}}}
	if _, err := SubmittedUndo(t.Context(), submittedTestRoot(t, root), c); err == nil {
		t.Fatal("undo read a preimage the server did not check")
	}
}
