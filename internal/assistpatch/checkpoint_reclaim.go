package assistpatch

import (
	"context"
	"encoding/json"
	"os"
)

// The admission reserve lets this owner reclaim optional bodies using the same
// atomic replacement and peak old-plus-new capacity check as an ordinary save.
func (c *Checkpoints) reclaimPublishedExports(ctx context.Context) error {
	for {
		entries, err := os.ReadDir(c.directory)
		if err != nil {
			return Unavailable()
		}
		changed := false
		blocked := false
		for _, entry := range entries {
			reclaimed, unavailable, err := c.reclaimPublishedExport(ctx, entry.Name())
			if err != nil {
				return err
			}
			changed = reclaimed || changed
			blocked = unavailable || blocked
		}
		if !blocked {
			return nil
		}
		if !changed {
			return Refuse("assist checkpoint limit reached")
		}
	}
}

func (c *Checkpoints) reclaimPublishedExport(ctx context.Context, name string) (bool, bool, error) {
	compact, err := c.compactedExport(ctx, name)
	if err != nil || compact == nil {
		return false, false, err
	}
	if err := c.capacity(name, len(compact)); err != nil {
		if !checkpointCapacityRefusal(err) {
			return false, false, err
		}
		return false, true, nil
	}
	if err := c.replace(ctx, name, compact); err != nil {
		return false, false, err
	}
	return true, false, nil
}

func (c *Checkpoints) compactedExport(ctx context.Context, name string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(name) != len(CheckpointName("")) {
		return nil, nil
	}
	body, err := c.checkpointBytes(ctx, name)
	if err != nil {
		return nil, nil
	} // Unknown bytes stay charged and untouched.
	records, err := decodeCheckpoint(body)
	if err != nil || len(records) == 0 {
		return nil, nil
	}
	changed := false
	for i := range records {
		if CheckpointName(records[i].Manifest.Run) != name || !records[i].Valid() {
			return nil, nil
		}
		changed = reclaimExportBodies(&records[i]) || changed
	}
	if !changed {
		return nil, nil
	}
	compact, err := json.Marshal(records)
	if err != nil {
		return nil, Unavailable()
	}
	return compact, nil
}
