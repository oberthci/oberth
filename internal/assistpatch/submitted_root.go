package assistpatch

import (
	"os"
	"path/filepath"
)

// OpenSubmittedRoot binds patch authority before the authored command starts.
// Compare the opened directory with its prepared name; OpenRoot itself follows
// a symlink in that name. All later reads and writes must retain this handle.
func OpenSubmittedRoot(dir string) (*os.Root, error) {
	dir = filepath.Clean(dir)
	prepared, err := os.Lstat(dir)
	if err != nil || !prepared.IsDir() {
		return nil, Refuse("patch path outside source")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, Unavailable()
	}
	opened, err := root.Stat(".")
	if err != nil || !os.SameFile(prepared, opened) || CheckSubmittedRoot(root) != nil {
		_ = root.Close()
		return nil, Refuse("patch path outside source")
	}
	return root, nil
}

// CheckSubmittedRoot ensures a pathname-based authored rerun still sees the
// delivered directory. It never replaces or reopens the retained handle.
func CheckSubmittedRoot(root *os.Root) error {
	if root == nil {
		return Refuse("hold has no delivered source")
	}
	named, err := os.Lstat(root.Name())
	opened, statErr := root.Stat(".")
	if err != nil || statErr != nil || !named.IsDir() || !os.SameFile(named, opened) {
		return Refuse("patch path outside source")
	}
	return nil
}
