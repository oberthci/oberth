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

func checkpointFreeSpace(path string) (int64, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(path, &stat); err != nil {
		return 0, err
	}
	if stat.Bsize <= 0 || stat.Bavail > uint64(math.MaxInt64/int64(stat.Bsize)) {
		return 0, Unavailable()
	}
	return int64(stat.Bavail) * int64(stat.Bsize), nil
}

func checkpointVolumeFull(cause error) error {
	e := publicerr.New(publicerr.InvalidTransition, "state volume is full", "Free space or expand the server state volume, then retry the repair.", cause)
	e.ID = "assist_patch"
	return e
}

func (c *Checkpoints) admitCheckpoint(name string, size int, free int64) error {
	return checkpointSpaceFits(c.capacity(name, size), size, free)
}

func checkpointSpaceFits(err error, size int, free int64) error {
	if err != nil && !checkpointCapacityRefusal(err) {
		return err
	}
	// Keep the existing archive-transfer reserve for colocated state writes.
	// Charge the entire temporary replacement while the prior head still exists.
	if free < int64(size)+logcontract.ArchiveTransferReserve {
		return checkpointVolumeFull(nil)
	}
	return err
}

func (c *Checkpoints) removeEnded(ctx context.Context, candidate endedCheckpoint, ended func(context.Context, string) (time.Time, func(), error)) (int64, error) {
	finished, release, err := ended(ctx, candidate.run)
	if release != nil {
		defer release()
	}
	if err != nil || finished.IsZero() {
		return 0, ctx.Err() // Busy, live and unknown owners remain protected.
	}
	path := filepath.Join(c.directory, candidate.name)
	info, err := os.Lstat(path)
	if err != nil {
		return 0, Unavailable()
	}
	allocated, known := logcontract.FileStorage(info)
	if !known {
		return 0, Unavailable()
	}
	if err := os.Remove(path); err != nil {
		return 0, Unavailable()
	}
	if err := syncCheckpointDirectory(c.directory); err != nil {
		return 0, err
	}
	return allocated.Allocated, nil
}
