package assistpatch

import (
	"context"
	"os"
	"sort"
	"time"

	"github.com/oberthci/oberth/internal/publicerr"
)

func checkpointCapacityRefusal(err error) bool {
	reason := publicerr.Classify(err).Reason()
	return reason == "assist checkpoint limit reached" || reason == "state volume is full"
}

func checkpointLimit() error {
	e := publicerr.New(publicerr.InvalidTransition, "assist checkpoint limit reached", "Cancel a live repair to free checkpoint space (2200 MiB / 256 runs); ask an administrator if it stays full.", nil)
	e.ID = "assist_patch"
	return e
}

type endedCheckpoint struct {
	name     string
	run      string
	finished time.Time
}

// The caller holds the storage mutex. Read only one bounded body at a time;
// sorting retains names and finish times, never all saved patch bytes.
func (c *Checkpoints) reclaimEnded(ctx context.Context, name string, size int, ended func(context.Context, string) (time.Time, func(), error)) error {
	// Capacity removes unpublished crash temporaries before the physical sample.
	err := c.capacity(name, size)
	free, spaceErr := c.freeSpace(c.directory)
	if spaceErr != nil {
		return checkpointVolumeFull(spaceErr)
	}
	err = checkpointSpaceFits(err, size, free)
	if err == nil || !checkpointCapacityRefusal(err) || ended == nil {
		return err
	}
	candidates, err := c.endedCheckpoints(ctx, name, ended)
	if err != nil {
		return err
	}
	sortEnded(candidates)
	for _, candidate := range candidates {
		if err := ctx.Err(); err != nil {
			return err
		}
		freed, err := c.removeEnded(ctx, candidate, ended)
		if err != nil {
			return err
		}
		free.bytes += freed.bytes
		if free.inodes < 2 {
			free.inodes += freed.inodes
		}
		err = c.admitCheckpoint(name, size, free)
		if err == nil || !checkpointCapacityRefusal(err) {
			return err
		}
	}
	return c.admitCheckpoint(name, size, free)
}

// Oldest finish first; equal times go by name.
func sortEnded(candidates []endedCheckpoint) {
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].finished.Equal(candidates[j].finished) {
			return candidates[i].name < candidates[j].name
		}
		return candidates[i].finished.Before(candidates[j].finished)
	})
}

func (c *Checkpoints) endedCheckpoints(ctx context.Context, name string, ended func(context.Context, string) (time.Time, func(), error)) ([]endedCheckpoint, error) {
	entries, err := os.ReadDir(c.directory)
	if err != nil {
		return nil, Unavailable()
	}
	var candidates []endedCheckpoint
	for _, entry := range entries {
		if entry.Name() == name || !checkpointFileName(entry.Name()) {
			continue
		}
		run, invalid, err := c.checkpointRun(ctx, entry.Name())
		if err != nil || invalid {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			continue
		}
		finished, release, err := ended(ctx, run)
		if release != nil {
			release()
		}
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			continue
		}
		if !finished.IsZero() {
			candidates = append(candidates, endedCheckpoint{name: entry.Name(), run: run, finished: finished})
		}
	}
	return candidates, nil
}
