package gitcache_test

import (
	"os"
	"syscall"
)

func writeExecutable(path string, body []byte) error {
	// Other parallel tests must not fork with this executable open for writing.
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	return os.WriteFile(path, body, 0700)
}
