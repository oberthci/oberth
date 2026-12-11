package assistpatch

import (
	"context"
	"crypto/rand"
	"os"
	"path/filepath"
)

// ApplySubmitted replaces regular source files; it never edits through links.
// started distinguishes validation refusals from potentially interrupted writes.
// The caller retains the verified delivered root across validation and writes.
func ApplySubmitted(ctx context.Context, root *os.Root, c Capture) (started bool, err error) {
	if err := validateSubmission(c); err != nil {
		return false, err
	}
	if err := checkSubmissionPreimages(ctx, root, c); err != nil {
		return false, err
	}
	for _, p := range Paths(c.Changes) {
		if err := ctx.Err(); err != nil {
			return started, err
		}
		if err := submissionParents(root, p); err != nil {
			return started, err
		}
		parent := filepath.Dir(p)
		started = true
		if err := root.MkdirAll(parent, 0700); err != nil {
			return true, Refuse("patch path outside source")
		}
		d, err := root.OpenRoot(parent)
		if err != nil {
			return true, Refuse("patch path outside source")
		}
		err = replaceSubmitted(d, filepath.Base(p), c.Changes[p].File)
		_ = d.Close()
		if err != nil {
			return true, err
		}
	}
	return started, nil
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
func CheckSubmitted(ctx context.Context, root *os.Root, c Capture) error {
	if err := validateSubmission(c); err != nil {
		return err
	}
	for p, change := range c.Changes {
		f, err := submittedFile(ctx, root, p)
		if err != nil || f.Stamp() != change.File.Stamp() {
			return Refuse("captured source changed")
		}
	}
	return nil
}

func checkSubmissionPreimages(ctx context.Context, root *os.Root, c Capture) error {
	for _, p := range Paths(c.Changes) {
		current, err := submittedFile(ctx, root, p)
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
