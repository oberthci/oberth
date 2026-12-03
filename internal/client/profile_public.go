package client

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// SelectedPublicProfile inspects only the selected profile's unique installation.json.
func SelectedPublicProfile(base, name string) (Profile, string, error) {
	return loadProfileWithReader(base, name, func(dir string) (Profile, error) {
		data, err := readProfilePublicFile(dir, "installation.json", "")
		if err != nil {
			return Profile{}, err
		}
		p, err := parseProfile(dir, data)
		if err == nil {
			_, err = publicProfileFileInfo(dir, "installation.json", p.AdminKey)
		}
		return p, err
	})
}

// ReadProfileCertificate opens only the exact public certificate named by the profile.
func ReadProfileCertificate(dir string, p Profile) ([]byte, error) {
	path := p.AdminCert
	if path == "" {
		path = filepath.Join(dir, "admin.crt")
	}
	if filepath.Dir(path) != dir || filepath.Ext(path) != ".crt" {
		return nil, fileFailure(path, "read", nil)
	}
	return readProfilePublicFile(dir, filepath.Base(path), p.AdminKey)
}

func readProfilePublicFile(dir, name, key string) ([]byte, error) {
	info, err := publicProfileFileInfo(dir, name, key)
	if err != nil {
		return nil, err
	}
	return readCheckedFile(filepath.Join(dir, name), false, info)
}

func publicProfileFileInfo(dir, name, key string) (fs.FileInfo, error) {
	path := filepath.Join(dir, name)
	info, err := os.Lstat(path)
	if err != nil || !uniqueProfileFile(info) {
		return nil, fileFailure(path, "read", err)
	}
	keys := []string{filepath.Join(dir, "admin.key"), filepath.Join(dir, UplinkPushKeyFile), filepath.Join(dir, "token")}
	if key != "" {
		keys = append(keys, key)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fileFailure(path, "read", err)
	}
	exactName := false
	for _, entry := range entries {
		exactName = exactName || entry.Name() == name
		lower := strings.ToLower(entry.Name())
		if strings.HasSuffix(lower, ".key") || strings.HasSuffix(lower, ".key.tmp") {
			keys = append(keys, filepath.Join(dir, entry.Name()))
		}
	}
	if !exactName {
		return nil, fileFailure(path, "read", nil)
	}
	if !distinctFromPrivateFiles(info, keys) {
		return nil, fileFailure(path, "read", nil)
	}
	return info, nil
}

func distinctFromPrivateFiles(info fs.FileInfo, keys []string) bool {
	for _, keyPath := range keys {
		private, err := os.Stat(keyPath)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || os.SameFile(info, private) {
			return false
		}
	}
	return true
}

func matchesProfileFile(expected, info fs.FileInfo) bool {
	return expected == nil || os.SameFile(expected, info) && uniqueProfileFile(info)
}

func uniqueProfileFile(info fs.FileInfo) bool {
	if info == nil || !info.Mode().IsRegular() {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Nlink == 1
}
