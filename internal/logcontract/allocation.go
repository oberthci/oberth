package logcontract

import (
	"os"
	"syscall"
)

// FileStorage uses allocated filesystem blocks, including sparse-file holes.
// False withholds headroom on a filesystem that cannot report allocation.
func FileStorage(info os.FileInfo) (StorageBytes, bool) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Blocks < 0 {
		return StorageBytes{Logical: info.Size()}, false
	}
	return StorageBytes{Logical: info.Size(), Allocated: stat.Blocks * 512}, true
}
