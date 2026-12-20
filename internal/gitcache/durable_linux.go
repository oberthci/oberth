package gitcache

import (
	"os"

	"golang.org/x/sys/unix"
)

func syncMirrorRefs(repo *os.File) error {
	return unix.Syncfs(int(repo.Fd()))
}
