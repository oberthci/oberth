//go:build unix

package sourceplugin

import (
	"os"
	"syscall"
)

func socketPathFits(path string) bool {
	return len(path) < len(syscall.RawSockaddrUnix{}.Path)
}

func socketOwnedByCurrentUser(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == uint32(os.Geteuid())
}
