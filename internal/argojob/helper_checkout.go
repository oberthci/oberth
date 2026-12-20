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
	if err = os.Mkdir(newDir, 0700); err != nil {
		return err
	}
	if _, err = staged.file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if err = assistpatch.UnpackCheckout(ctx, staged.file, newDir, staged.request.FixSHA, sourcedelivery.MaxMainArchiveBytes); err != nil {
		return err
	}
	if err = o.checkCheckoutCWD(newDir); err != nil {
		return err
	}
	old, err := checkoutMembers(root, ".", filepath.Base(dir))
	if err != nil {
		return err
	}
	fresh, err := checkoutMembers(root, filepath.Join(filepath.Base(dir), "new"), "")
	if err != nil {
		return err
	}
	keep, err = switchCheckout(ctx, root, filepath.Base(dir), old, fresh)
	if keep {
		// If even rollback failed, no command may run against the mixed tree.
		o.closeLocked()
	}
	if err != nil {
		return err
	}
	// The staged backup is inside the source mount. A failed cleanup must
	// never leave an authored rerun able to read those discarded Pod edits.
	if err = removeCheckout(root, filepath.Base(dir)); err != nil {
		o.closeLocked()
		return err
	}
	keep = true // The staging directory was removed successfully.
	return nil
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

func switchCheckout(ctx context.Context, root *os.Root, stage string, old, fresh []string) (bool, error) {
	saved, prepared := filepath.Join(stage, "old"), filepath.Join(stage, "new")
	if err := root.Mkdir(saved, 0700); err != nil {
		return false, err
	}
	n, err := moveCheckoutMembers(ctx, root, old, ".", saved)
	if err != nil {
		undo := undoCheckoutMoves(root, old[:n], saved, ".")
		return undo != nil, errors.Join(err, undo)
	}
	n, err = moveCheckoutMembers(ctx, root, fresh, prepared, ".")
	if err == nil {
		return false, nil
	}
	undo := errors.Join(undoCheckoutMoves(root, fresh[:n], ".", prepared), undoCheckoutMoves(root, old, saved, "."))
	return undo != nil, errors.Join(err, undo)
}

func moveCheckoutMembers(ctx context.Context, root *os.Root, names []string, from, to string) (int, error) {
	for index, name := range names {
		if err := ctx.Err(); err != nil {
			return index, err
		}
		if err := root.Rename(filepath.Join(from, name), filepath.Join(to, name)); err != nil {
			return index, err
		}
	}
	return len(names), ctx.Err()
}

func undoCheckoutMoves(root *os.Root, names []string, from, to string) error {
	var failures error
	for _, name := range slices.Backward(names) {
		failures = errors.Join(failures, root.Rename(filepath.Join(from, name), filepath.Join(to, name)))
	}
	return failures
}
