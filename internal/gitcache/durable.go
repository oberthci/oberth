package gitcache

import (
	"errors"
	"os"
	"path/filepath"
)

const recordTempPrefix = ".oberth-record-"

func writeDurable(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), recordTempPrefix)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close(); _ = os.Remove(f.Name()) }()
	if _, err = f.Write(data); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	d, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	return errors.Join(d.Sync(), d.Close())
}

// removeDurable invalidates a record without creating and syncing an empty
// replacement inode. The directory sync precedes any dependent reference move.
func removeDurable(path string) error {
	if info, err := os.Lstat(path); err == nil && info.IsDir() {
		return unavailable("invalidate snapshot record", errors.New("record is a directory"))
	} else if err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	d, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	return errors.Join(d.Sync(), d.Close())
}
