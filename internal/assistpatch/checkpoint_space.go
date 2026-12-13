package assistpatch

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/publicerr"
)

type checkpointSpace struct {
	bytes  int64
	inodes uint64
}

func checkpointFreeSpace(path string) (checkpointSpace, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(path, &stat); err != nil {
		return checkpointSpace{}, err
	}
	return checkpointStatSpace(stat)
}

func checkpointStatSpace(stat syscall.Statfs_t) (checkpointSpace, error) {
	if stat.Bsize <= 0 || stat.Bavail > uint64(math.MaxInt64/int64(stat.Bsize)) {
		return checkpointSpace{}, Unavailable()
	}
	if stat.Files == 0 {
		stat.Ffree = math.MaxUint64
	}
	return checkpointSpace{bytes: int64(stat.Bavail) * int64(stat.Bsize), inodes: stat.Ffree}, nil
}

func checkpointVolumeFull(cause error) error {
	e := publicerr.New(publicerr.InvalidTransition, "state volume is full", "Free space or expand the server state volume, then retry the repair.", cause)
	e.ID = "assist_patch"
	return e
}

func (c *Checkpoints) admitCheckpoint(name string, size int, free checkpointSpace) error {
	return checkpointSpaceFits(c.capacity(name, size), size, free)
}

func checkpointSpaceFits(err error, size int, free checkpointSpace) error {
	if err != nil && !checkpointCapacityRefusal(err) {
		return err
	}
	// Keep the existing archive-transfer reserve for colocated state writes.
	// Charge the temporary file and leave one inode for colocated state writes.
	if free.bytes < int64(size)+logcontract.ArchiveTransferReserve || free.inodes < 2 {
		return checkpointVolumeFull(nil)
	}
	return err
}

func (c *Checkpoints) removeEnded(ctx context.Context, candidate endedCheckpoint, ended func(context.Context, string) (time.Time, func(), error)) (checkpointSpace, error) {
	finished, release, err := ended(ctx, candidate.run)
	if release != nil {
		defer release()
	}
	if err != nil || finished.IsZero() {
		return checkpointSpace{}, ctx.Err() // Busy, live and unknown owners remain protected.
	}
	path := filepath.Join(c.directory, candidate.name)
	info, err := os.Lstat(path)
	if err != nil {
		return checkpointSpace{}, Unavailable()
	}
	allocated, known := logcontract.FileStorage(info)
	if !known {
		return checkpointSpace{}, Unavailable()
	}
	if err := os.Remove(path); err != nil {
		return checkpointSpace{}, Unavailable()
	}
	if err := syncCheckpointDirectory(c.directory); err != nil {
		return checkpointSpace{}, err
	}
	return checkpointSpace{bytes: allocated.Allocated, inodes: 1}, nil
}
