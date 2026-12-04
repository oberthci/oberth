// Package serverstate checks private server state ownership and permissions.
//
// Spec: docs/plans/c11-cli-and-server-composition.md#daemon-composition-and-local-authority
package serverstate

import (
	"os"
	"syscall"
)

// Safe permits the server owner and its own Pod group, without other access
// or group execute on files. Callers use Lstat so links are never trusted.
func Safe(info os.FileInfo, directory bool) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) {
		return false
	}
	if info.Mode().Perm()&0070 != 0 && stat.Gid != uint32(os.Getegid()) {
		return false
	}
	if directory {
		return info.IsDir() && info.Mode().Perm()&0007 == 0
	}
	return info.Mode().IsRegular() && info.Mode().Perm()&0017 == 0
}
