package client

import (
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"unicode/utf8"
)

// SelectedPublicProfile reads only the fixed installation.json. Paths in its
// contents are metadata, never file-access authority for local inspection.
func SelectedPublicProfile(base, name string) (Profile, string, error) {
	return loadProfileWithReader(base, name, func(dir string) (Profile, error) {
		path := filepath.Join(dir, "installation.json")
		info, err := os.Lstat(path)
		if err != nil || !safeInspectionFile(info) {
			return Profile{}, fileFailure(path, "profile", nil)
		}
		data, err := readCheckedFile(path, true, info)
		if err != nil || !utf8.Valid(data) {
			return Profile{}, fileFailure(path, "profile", nil)
		}
		return parseProfile(dir, data)
	})
}

func matchesProfileFile(expected, info fs.FileInfo) bool {
	return expected == nil || os.SameFile(expected, info) && safeInspectionFile(info)
}

func safeInspectionFile(info fs.FileInfo) bool {
	if info == nil || !info.Mode().IsRegular() || info.Mode() & ^fs.FileMode(0600) != 0 || !owned(info, 077) {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Nlink == 1 && info.Size() <= 1<<20
}
