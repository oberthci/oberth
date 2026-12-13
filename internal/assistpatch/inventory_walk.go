package assistpatch

import (
	"cmp"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"syscall"
)

// Bound directory enumeration before sorting or visiting its children.
func walkInventory(ctx context.Context, root string, limit int, visit fs.WalkDirFunc) error {
	info, err := os.Lstat(root)
	if err != nil {
		return visit(root, nil, err)
	}
	w := inventoryWalker{ctx: ctx, remaining: limit, visit: visit}
	return w.walk(root, fs.FileInfoToDirEntry(info))
}

type inventoryWalker struct {
	ctx       context.Context
	remaining int
	visit     fs.WalkDirFunc
}

func (w *inventoryWalker) walk(path string, entry fs.DirEntry) error {
	if err := w.visit(path, entry, nil); err != nil {
		if errors.Is(err, filepath.SkipDir) && entry.IsDir() {
			return nil
		}
		return err
	}
	if !entry.IsDir() {
		return nil
	}
	entries, err := w.readDirectory(path)
	if err != nil {
		return err
	}
	for _, child := range entries {
		if err := w.walk(filepath.Join(path, child.Name()), child); err != nil {
			return err
		}
	}
	return nil
}

func (w *inventoryWalker) readDirectory(path string) ([]fs.DirEntry, error) {
	f, err := os.OpenFile(path, sourceReadFlags|syscall.O_DIRECTORY, 0)
	if err != nil {
		return nil, Unavailable()
	}
	defer f.Close()
	var entries []fs.DirEntry
	for {
		if err := w.ctx.Err(); err != nil {
			return nil, err
		}
		batch, err := f.ReadDir(min(256, w.remaining+1))
		w.remaining -= len(batch)
		if w.remaining < 0 {
			return nil, Refuse("assist inventory too large")
		}
		entries = append(entries, batch...)
		if errors.Is(err, io.EOF) {
			slices.SortFunc(entries, func(a, b fs.DirEntry) int { return cmp.Compare(a.Name(), b.Name()) })
			return entries, nil
		}
		if err != nil {
			return nil, Unavailable()
		}
	}
}
