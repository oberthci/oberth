package assistpatch

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/oberthci/oberth/internal/publicerr"
)

func checkpointCapacityRefusal(err error) bool {
	return publicerr.Classify(err).Reason() == "assist checkpoint limit reached"
}

func checkpointLimit() error {
	e := publicerr.New(publicerr.InvalidTransition, "assist checkpoint limit reached", "Cancel a live repair to free checkpoint space (3 GiB / 256 runs); ask an administrator if it stays full.", nil)
	e.ID = "assist_patch"
	return e
}

type endedCheckpoint struct {
	name     string
	finished time.Time
}

// The caller holds the storage mutex. Read only one bounded body at a time;
// sorting retains names and finish times, never all saved patch bytes.
func (c *Checkpoints) reclaimEnded(ctx context.Context, name string, size int, ended func(context.Context, string) (time.Time, error)) error {
	err := c.capacity(name, size)
	if err == nil || !checkpointCapacityRefusal(err) || ended == nil {
		return err
	}
	candidates, err := c.endedCheckpoints(ctx, name, ended)
	if err != nil {
		return err
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].finished.Equal(candidates[j].finished) {
			return candidates[i].name < candidates[j].name
		}
		return candidates[i].finished.Before(candidates[j].finished)
	})
	for _, candidate := range candidates {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := os.Remove(filepath.Join(c.directory, candidate.name)); err != nil {
			return Unavailable()
		}
		if err := syncCheckpointDirectory(c.directory); err != nil {
			return err
		}
		err := c.capacity(name, size)
		if err == nil || !checkpointCapacityRefusal(err) {
			return err
		}
	}
	return c.capacity(name, size)
}

func (c *Checkpoints) endedCheckpoints(ctx context.Context, name string, ended func(context.Context, string) (time.Time, error)) ([]endedCheckpoint, error) {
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
		finished, err := ended(ctx, run)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			continue
		}
		if !finished.IsZero() {
			candidates = append(candidates, endedCheckpoint{entry.Name(), finished})
		}
	}
	return candidates, nil
}
