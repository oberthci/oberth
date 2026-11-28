package runlog

import (
	"os"
	"syscall"

	"github.com/oberthci/oberth/internal/logcontract"
)

func (s *Store) closeReader(file *os.File) error {
	err := file.Close()
	s.readers.Delete(file)
	return err
}

// Linked readers are charged by directory inventory. Count each unlinked inode
// once, even when several snapshots still hold its allocation open.
func (s *Store) readerUsage(out *logcontract.StoragePreview) {
	seen := map[[2]uint64]bool{}
	s.readers.Range(func(raw, _ any) bool {
		out.OpenReaderCount++
		info, err := raw.(*os.File).Stat()
		if err != nil {
			out.Complete = false
			return true
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok {
			out.Complete = false
			return true
		}
		id := [2]uint64{uint64(stat.Dev), uint64(stat.Ino)}
		if stat.Nlink != 0 || seen[id] {
			return true
		}
		seen[id] = true
		size, known := logcontract.FileStorage(info)
		out.Complete = out.Complete && known
		out.OpenReaderFiles++
		addBytes(&out.OpenReaders, size)
		return true
	})
}
