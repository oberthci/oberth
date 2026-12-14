package testwait

import (
	"os"
	"syscall"
)

// WriteExecutable writes a fixture without letting concurrent forks inherit
// its writable descriptor. It has the same file and error semantics as os.WriteFile.
func WriteExecutable(path string, body []byte, mode os.FileMode) error {
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	return os.WriteFile(path, body, mode)
}
