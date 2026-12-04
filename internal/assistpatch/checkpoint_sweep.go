package assistpatch

import (
	"context"
	"encoding/hex"
	"errors"
	"os"
	"slices"
	"sort"
	"strings"

	"github.com/oberthci/oberth/internal/serverstate"
)

type checkpointCandidate struct {
	name string
	info os.FileInfo
}

// Sweep lists and stats private files under the storage mutex, then reads,
// decodes and resolves durable ownership outside it. Each mutation rechecks the
// snapshot: a concurrent Save replaces the inode even if content is unchanged.
// retain protects decoded live owners. Invalid contents cannot authorize recovery
// and are deleted without an ownership lookup.
func (c *Checkpoints) Sweep(ctx context.Context, retain func(context.Context, string, string) (bool, error)) error {
	c.mu.Lock()
	candidates, err := c.sweepCandidates(ctx)
	c.mu.Unlock()
	if err != nil {
		return err
	}
	var failures []error
	for _, candidate := range candidates {
		if err := ctx.Err(); err != nil {
			return errors.Join(append(failures, err)...)
		}
		c.mu.Lock()
		c.sweepAfter = candidate.name
		c.mu.Unlock()
		if checkpointFileName(candidate.name) {
			run, invalid, err := c.checkpointRun(ctx, candidate.name)
			if err != nil {
				failures = append(failures, err)
				continue
			}
			if !invalid {
				keep, err := retain(ctx, run, candidate.name)
				if err != nil || keep {
					failures = append(failures, err)
					continue
				}
			}
		}
		c.mu.Lock()
		err := c.sweepCandidate(ctx, candidate)
		c.mu.Unlock()
		failures = append(failures, err)
	}
	return errors.Join(failures...)
}

func (c *Checkpoints) sweepCandidates(ctx context.Context) ([]checkpointCandidate, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if _, err := os.Lstat(c.directory); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if !c.privateDirectory() {
		return nil, Unavailable()
	}
	root, err := os.OpenRoot(c.directory)
	if err != nil {
		return nil, Unavailable()
	}
	defer root.Close()
	entries, err := os.ReadDir(c.directory)
	if err != nil {
		return nil, Unavailable()
	}
	// Remove pre-release quarantine contents before their directory so older
	// releases can save checkpoints after rollback. Root never follows links.
	if err := root.RemoveAll("quarantine"); err != nil {
		return nil, Unavailable()
	}
	if err := syncCheckpointDirectory(c.directory); err != nil {
		return nil, err
	}
	return c.sweepEntries(ctx, root, entries)
}

func (c *Checkpoints) sweepEntries(ctx context.Context, root *os.Root, entries []os.DirEntry) ([]checkpointCandidate, error) {
	var candidates []checkpointCandidate
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name := entry.Name()
		if name == "quarantine" {
			continue
		}
		info, err := root.Lstat(name)
		if err != nil {
			return nil, Unavailable()
		}
		candidate := checkpointCandidate{name: name, info: info}
		if !serverstate.Safe(info, false) || !strings.HasPrefix(name, ".checkpoint-") && !checkpointFileName(name) {
			continue // Links, unsafe and unrecognized files have no sweep ownership.
		}
		candidates = append(candidates, candidate)
	}
	// Resume after the last attempted file so a few unavailable owners cannot
	// spend every bounded pass ahead of the same unvisited checkpoints.
	start := sort.Search(len(candidates), func(i int) bool { return candidates[i].name > c.sweepAfter })
	return slices.Concat(candidates[start:], candidates[:start]), nil
}

func (c *Checkpoints) sweepCandidate(ctx context.Context, candidate checkpointCandidate) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !c.privateDirectory() {
		return Unavailable()
	}
	root, err := os.OpenRoot(c.directory)
	if err != nil {
		return Unavailable()
	}
	defer root.Close()
	info, err := root.Lstat(candidate.name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return Unavailable()
	}
	if !os.SameFile(info, candidate.info) || info.Size() != candidate.info.Size() || info.Mode() != candidate.info.Mode() || !info.ModTime().Equal(candidate.info.ModTime()) {
		return nil
	}
	if err := root.Remove(candidate.name); err != nil {
		return Unavailable()
	}
	return syncCheckpointDirectory(c.directory)
}

func (c *Checkpoints) checkpointRun(ctx context.Context, name string) (string, bool, error) {
	body, err := c.checkpointBytes(ctx, name)
	if err != nil {
		return "", false, err
	}
	records, err := decodeCheckpoint(body)
	if err != nil || len(records) == 0 {
		return "", true, nil
	}
	run := records[0].Manifest.Run
	for _, record := range records {
		if run == "" || record.Manifest.Run != run || CheckpointName(run) != name {
			return "", true, nil
		}
	}
	return run, false, nil
}

func checkpointFileName(name string) bool {
	digest, ok := strings.CutSuffix(name, ".json")
	if !ok || len(digest) != 64 {
		return false
	}
	_, err := hex.DecodeString(digest)
	return err == nil
}
