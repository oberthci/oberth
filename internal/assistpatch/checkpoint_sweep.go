package assistpatch

import (
	"context"
	"encoding/hex"
	"errors"
	"os"
	"strings"
)

// Sweep removes unpublished temporary files and checkpoints whose durable owner
// no longer needs them. Lookup failures retain bytes and are retried by recovery.
// The same gate as Save prevents a sweep from removing a newly published file.
func (c *Checkpoints) Sweep(ctx context.Context, retain func(context.Context, string) (bool, error)) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := os.Lstat(c.directory); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if !c.privateDirectory() {
		return Unavailable()
	}
	root, err := os.OpenRoot(c.directory)
	if err != nil {
		return Unavailable()
	}
	defer root.Close()
	entries, err := os.ReadDir(c.directory)
	if err != nil {
		return Unavailable()
	}
	var failures []error
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			failures = append(failures, err)
			break
		}
		if err := c.sweepFile(ctx, root, entry.Name(), retain); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(append(failures, syncCheckpointDirectory(c.directory))...)
}

func (c *Checkpoints) sweepFile(ctx context.Context, root *os.Root, name string, retain func(context.Context, string) (bool, error)) error {
	temporary := strings.HasPrefix(name, ".checkpoint-")
	if !temporary && !checkpointFileName(name) {
		return nil
	}
	info, err := root.Lstat(name)
	if err != nil || !safeCheckpointState(info, false) {
		return Unavailable()
	}
	if !temporary {
		run, err := c.checkpointRun(name)
		if err != nil {
			return err
		}
		keep, err := retain(ctx, run)
		if err != nil || keep {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return root.Remove(name)
}

func (c *Checkpoints) checkpointRun(name string) (string, error) {
	records, err := c.readFile(name)
	if err != nil || len(records) == 0 {
		return "", Unavailable()
	}
	run := records[0].Manifest.Run
	for _, record := range records {
		if run == "" || record.Manifest.Run != run || checkpointName(run) != name {
			return "", Unavailable()
		}
	}
	return run, nil
}

func checkpointFileName(name string) bool {
	digest, ok := strings.CutSuffix(name, ".json")
	if !ok || len(digest) != 64 {
		return false
	}
	_, err := hex.DecodeString(digest)
	return err == nil
}
