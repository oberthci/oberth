package assistpatch

import (
	"context"
	"os"
	"path/filepath"
	"slices"
)

// Undo restores what one submission replaced: the preimage of every file it
// writes, with its permissions, and the parent directories it creates.
type Undo struct {
	Files map[string]File
	Modes map[string]os.FileMode
	Wrote map[string]Stamp
	Dirs  []string // Deepest first.
}

// SubmittedUndo reads, before ApplySubmitted, the bytes that it will replace.
// A path that already holds the submitted file is not written and not undone.
func SubmittedUndo(ctx context.Context, root *os.Root, c Capture) (Undo, error) {
	u := Undo{Files: map[string]File{}, Modes: map[string]os.FileMode{}, Wrote: map[string]Stamp{}}
	if err := validateSubmission(c); err != nil {
		return u, err
	}
	created := map[string]bool{}
	for _, p := range Paths(c.Changes) {
		current, err := submittedFile(ctx, root, p)
		if err != nil {
			return u, err
		}
		if current.Stamp() == c.Changes[p].File.Stamp() {
			continue
		}
		// As ApplySubmitted: only the bounded preimage the server checked.
		if current.Stamp() != c.Changes[p].Before {
			return u, Refuse("patch does not match source")
		}
		u.Files[p], u.Wrote[p] = current, c.Changes[p].File.Stamp()
		if info, err := root.Lstat(p); err == nil {
			u.Modes[p] = info.Mode().Perm()
		}
		for dir := filepath.Dir(p); dir != "."; dir = filepath.Dir(dir) {
			if _, err := root.Lstat(dir); os.IsNotExist(err) && !created[dir] {
				created[dir] = true
				u.Dirs = append(u.Dirs, dir)
			}
		}
	}
	slices.SortFunc(u.Dirs, func(a, b string) int { return len(b) - len(a) })
	return u, nil
}

// RevertSubmitted puts back each preimage whose path still holds the submitted
// bytes. A path edited since is left as it is; the first such path is reported.
func RevertSubmitted(ctx context.Context, root *os.Root, u Undo) error {
	var kept error
	for _, p := range Paths(u.Files) {
		current, err := submittedFile(ctx, root, p)
		if err != nil {
			return err
		}
		if current.Stamp() != u.Wrote[p] {
			if kept == nil {
				kept = Refuse("source changed after patch")
			}
			continue
		}
		d, err := root.OpenRoot(filepath.Dir(p))
		if err != nil {
			return Refuse("patch path outside source")
		}
		name := filepath.Base(p)
		err = replaceSubmitted(d, name, u.Files[p])
		if mode, ok := u.Modes[p]; ok && err == nil && !u.Files[p].Deleted {
			err = d.Chmod(name, mode)
		}
		_ = d.Close()
		if err != nil {
			return Refuse("patch write refused")
		}
	}
	for _, dir := range u.Dirs {
		_ = root.Remove(dir) // Only an empty directory is removed.
	}
	return kept
}
