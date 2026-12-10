package assistpatch

import (
	"context"
	"crypto/rand"
	"os"
	"path/filepath"
)

// ApplySubmitted replaces regular source files; it never edits through links.
// Opening an os.Root keeps path traversal confined even during rename races.
func ApplySubmitted(ctx context.Context, dir string, c Capture) error {
	if err := validateSubmission(c); err != nil {
		return err
	}
	if err := checkSubmissionPreimages(ctx, dir, c); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return Unavailable()
	}
	defer root.Close()
	for _, p := range Paths(c.Changes) {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := submissionParents(root, p); err != nil {
			return err
		}
		parent := filepath.Dir(p)
		if err := root.MkdirAll(parent, 0700); err != nil {
			return Refuse("patch path outside source")
		}
		d, err := root.OpenRoot(parent)
		if err != nil {
			return Refuse("patch path outside source")
		}
		err = replaceSubmitted(d, filepath.Base(p), c.Changes[p].File)
		_ = d.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func replaceSubmitted(root *os.Root, name string, value File) error {
	if value.Deleted {
		if err := root.Remove(name); err != nil && !os.IsNotExist(err) {
			return Refuse("patch write refused")
		}
		return nil
	}
	temp := ".oberth-patch-" + rand.Text()
	mode := os.FileMode(0644)
	if value.Exec {
		mode = 0755
	}
	f, err := root.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return Refuse("patch write refused")
	}
	defer func() { _ = root.Remove(temp) }()
	_, err = f.Write(value.Data)
	closed := f.Close()
	if err != nil || closed != nil {
		return Refuse("patch write refused")
	}
	if err := root.Rename(temp, name); err != nil {
		return Refuse("patch write refused")
	}
	return nil
}

// CheckSubmitted returns no bodies or digests to the caller.
func CheckSubmitted(ctx context.Context, dir string, c Capture) error {
	if err := validateSubmission(c); err != nil {
		return err
	}
	for p, change := range c.Changes {
		f, err := submittedFile(ctx, dir, p)
		if err != nil || f.Stamp() != change.File.Stamp() {
			return Refuse("captured source changed")
		}
	}
	return nil
}

func checkSubmissionPreimages(ctx context.Context, dir string, c Capture) error {
	for _, p := range Paths(c.Changes) {
		current, err := submittedFile(ctx, dir, p)
		if err != nil {
			return err
		}
		change := c.Changes[p]
		if current.Stamp() != change.Before && current.Stamp() != change.File.Stamp() {
			return Refuse("patch does not match source")
		}
	}
	return nil
}
