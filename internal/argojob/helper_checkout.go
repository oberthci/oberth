package argojob

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/sourcedelivery"
)

// Keep the delivered directory itself in place: Argo may have mounted it at
// /work/src. Move only its contents, preserving parent mounts and the root FD.
func (o *holdOwner) installHeldCommit(ctx context.Context, staged *heldCommitArchive) error {
	root := o.runtime.submittedRoot
	if err := assistpatch.CheckSubmittedRoot(root); err != nil {
		return err
	}
	dir, err := os.MkdirTemp(root.Name(), ".oberth-checkout-")
	if err != nil {
		return err
	}
	keep := false
	defer func() {
		if !keep {
			_ = removeCheckout(root, filepath.Base(dir))
		}
	}()
	newDir := filepath.Join(dir, "new")
	if err = staged.unpack(ctx, newDir); err != nil {
		return err
	}
	if err = o.checkCheckoutCWD(newDir); err != nil {
		return err
	}
	stage := filepath.Base(dir)
	old, err := checkoutMembers(root, ".", stage)
	if err != nil {
		return err
	}
	prepared := filepath.Join(stage, "new")
	fresh, err := checkoutMembers(root, prepared, "")
	if err != nil {
		return err
	}
	save := checkoutMove{root: root, names: old, from: ".", to: filepath.Join(stage, "old")}
	keep, err = switchCheckout(ctx, save, checkoutMove{root: root, names: fresh, from: prepared, to: "."})
	if keep {
		// If even rollback failed, no command may run against the mixed tree.
		o.closeLocked()
	}
	if err != nil {
		return err
	}
	// The staged backup is inside the source mount. A failed cleanup must
	// never leave an authored rerun able to read those discarded Pod edits.
	if err = removeCheckout(root, stage); err != nil {
		o.closeLocked()
		return err
	}
	keep = true // The staging directory was removed successfully.
	return nil
}

func (c *heldCommitArchive) unpack(ctx context.Context, dir string) error {
	if err := os.Mkdir(dir, 0700); err != nil {
		return err
	}
	if _, err := c.file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	return assistpatch.UnpackCheckout(ctx, c.file, assistpatch.CheckoutTarget{Dir: dir, Commit: c.request.FixSHA, MaxBytes: sourcedelivery.MaxMainArchiveBytes})
}

// Tool caches such as a Go module cache keep read-only directories, which
// refuse the removal of their own files until they are writable.
func removeCheckout(root *os.Root, dir string) error {
	if root.RemoveAll(dir) == nil {
		return nil
	}
	_ = fs.WalkDir(root.FS(), filepath.ToSlash(dir), func(path string, entry fs.DirEntry, _ error) error {
		if entry != nil && entry.IsDir() {
			_ = root.Chmod(path, 0700)
		}
		return nil
	})
	return root.RemoveAll(dir)
}

func (o *holdOwner) checkCheckoutCWD(newDir string) error {
	relative, err := filepath.Rel(o.sourceRoot(), o.runtime.cwd)
	if err != nil || !filepath.IsLocal(relative) {
		return nil // The admitted command runs outside the delivered source.
	}
	info, err := os.Stat(filepath.Join(newDir, relative))
	if err != nil || !info.IsDir() {
		return assistpatch.Refuse("fix removes step working directory")
	}
	return nil
}

func checkoutMembers(root *os.Root, dir, skip string) ([]string, error) {
	file, err := root.Open(dir)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	names, err := file.Readdirnames(assistpatch.MaxInventory + 2)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if len(names) > assistpatch.MaxInventory+1 {
		return nil, assistpatch.Refuse("assist inventory too large")
	}
	return slices.DeleteFunc(names, func(name string) bool { return name == skip }), nil
}

// checkoutMove renames top-level members within one private source directory.
type checkoutMove struct {
	root     *os.Root
	names    []string
	from, to string
}

// switchCheckout reports true when a failed switch could not be undone.
func switchCheckout(ctx context.Context, save, install checkoutMove) (bool, error) {
	if err := save.root.Mkdir(save.to, 0700); err != nil {
		return false, err
	}
	n, err := save.run(ctx)
	if err != nil {
		undo := save.undo(n)
		return undo != nil, errors.Join(err, undo)
	}
	n, err = install.run(ctx)
	if err == nil {
		return false, nil
	}
	undo := errors.Join(install.undo(n), save.undo(len(save.names)))
	return undo != nil, errors.Join(err, undo)
}

func (m checkoutMove) run(ctx context.Context) (int, error) {
	for index, name := range m.names {
		if err := ctx.Err(); err != nil {
			return index, err
		}
		if err := m.root.Rename(filepath.Join(m.from, name), filepath.Join(m.to, name)); err != nil {
			return index, err
		}
	}
	return len(m.names), ctx.Err()
}

func (m checkoutMove) undo(n int) error {
	var failures error
	for _, name := range slices.Backward(m.names[:n]) {
		failures = errors.Join(failures, m.root.Rename(filepath.Join(m.to, name), filepath.Join(m.from, name)))
	}
	return failures
}
