package assistpatch

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"os"
	"slices"
	"sort"
	"strings"

	"github.com/oberthci/oberth/internal/serverstate"
)

const quarantineDirectory = "quarantine"

type checkpointCandidate struct {
	name       string
	run        string
	info       os.FileInfo
	quarantine bool
}

// Sweep snapshots private files, resolves durable ownership without the storage
// mutex, then rechecks each file before mutation. A concurrent Save replaces the
// inode and invalidates the snapshot, including when its content is unchanged.
func (c *Checkpoints) Sweep(ctx context.Context, retain func(context.Context, string) (bool, error)) error {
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
		if candidate.run != "" {
			keep, err := retain(ctx, candidate.run)
			if err != nil || keep {
				failures = append(failures, err)
				continue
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
	var candidates []checkpointCandidate
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name := entry.Name()
		if name == quarantineDirectory {
			continue
		}
		info, err := root.Lstat(name)
		if err != nil {
			return nil, Unavailable()
		}
		candidate := checkpointCandidate{name: name, info: info}
		candidate.quarantine = !serverstate.Safe(info, false)
		switch {
		case candidate.quarantine, strings.HasPrefix(name, ".checkpoint-"):
		case checkpointFileName(name):
			candidate.run, err = c.checkpointRun(name)
			candidate.quarantine = err != nil
		default:
			continue // Unrecognized, safe files have no sweep ownership.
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
	if candidate.quarantine {
		return quarantineCheckpoint(ctx, root, candidate.name)
	}
	if err := root.Remove(candidate.name); err != nil {
		return Unavailable()
	}
	return syncCheckpointDirectory(c.directory)
}

func quarantineCheckpoint(ctx context.Context, root *os.Root, name string) error {
	if err := root.Mkdir(quarantineDirectory, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return Unavailable()
	}
	info, err := root.Lstat(quarantineDirectory)
	if err != nil || !serverstate.Safe(info, true) {
		return Unavailable()
	}
	// Rename the entry itself, including links, without opening its target.
	// Unique names retain previous evidence when a bad checkpoint recurs.
	if err := root.Rename(name, quarantineDirectory+"/"+name+"-"+rand.Text()); err != nil {
		return Unavailable()
	}
	slog.WarnContext(ctx, "assist checkpoint quarantined", "file", name)
	quarantine, err := root.Open(quarantineDirectory)
	if err != nil {
		return Unavailable()
	}
	defer quarantine.Close()
	parent, err := root.Open(".")
	if err != nil {
		return Unavailable()
	}
	defer parent.Close()
	return errors.Join(quarantine.Sync(), parent.Sync())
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
