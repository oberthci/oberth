package installer

import (
	"os"
	"path/filepath"
)

// ResolveConfigPath resolves the existing prefix and appends any missing folders.
// Resolve only ancestors of the profile at entry; profile and file checks still
// inspect their final components. Checkout comparisons may resolve the full path.
func ResolveConfigPath(path string) (string, error) {
	if path == "" {
		return "", &os.PathError{Op: "resolve", Path: path, Err: os.ErrNotExist}
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	tail := ""
	for {
		resolved, err := filepath.EvalSymlinks(path)
		if err == nil {
			return filepath.Join(resolved, tail), nil
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		if _, linkErr := os.Lstat(path); !os.IsNotExist(linkErr) {
			return "", err
		}
		tail = filepath.Join(filepath.Base(path), tail)
		parent := filepath.Dir(path)
		if parent == path {
			return "", err
		}
		path = parent
	}
}
