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
	"time"

	"github.com/oberthci/oberth/internal/serverstate"
	"k8s.io/utils/clock"
)

const quarantineDirectory = "quarantine"

type checkpointCandidate struct {
	name       string
	info       os.FileInfo
	quarantine bool
}

// Sweep lists and stats private files under the storage mutex, then reads,
// decodes and resolves durable ownership outside it. Each mutation rechecks the
// snapshot: a concurrent Save replaces the inode even if content is unchanged.
// retain receives the decoded run (empty for invalid contents) and the filename;
// it protects resolved live owners. For invalid contents only, it may release
// unresolved ownership after a bounded number of consecutive failed lookups;
// Sweep then quarantines the unchanged file rather than deleting it.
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
			candidate.quarantine = invalid
			keep, err := retain(ctx, run, candidate.name)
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
	// A stuck quarantine entry must not stop live checkpoint reclamation.
	if err := pruneQuarantine(ctx, root, (clock.RealClock{}).Now().Add(-7*24*time.Hour)); err != nil {
		slog.WarnContext(ctx, "assist checkpoint quarantine prune failed", "error", err)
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
		if name == quarantineDirectory {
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
	// Unique names retain previous evidence when a bad checkpoint recurs.
	target := quarantineDirectory + "/" + name + "-" + rand.Text()
	if err := root.Rename(name, target); err != nil {
		return Unavailable()
	}
	// The retention window starts at quarantine, not at the checkpoint's last write.
	now := (clock.RealClock{}).Now()
	if err := root.Chtimes(target, now, now); err != nil {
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

func pruneQuarantine(ctx context.Context, root *os.Root, before time.Time) error {
	info, err := root.Lstat(quarantineDirectory)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || !serverstate.Safe(info, true) {
		return Unavailable()
	}
	quarantine, err := root.OpenRoot(quarantineDirectory)
	if err != nil {
		return Unavailable()
	}
	defer quarantine.Close()
	return pruneQuarantineEntries(ctx, quarantine, before)
}

func pruneQuarantineEntries(ctx context.Context, root *os.Root, before time.Time) error {
	dir, err := root.Open(".")
	if err != nil {
		return Unavailable()
	}
	defer dir.Close()
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return Unavailable()
	}
	changed := false
	var failed error
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			failed = Unavailable()
			continue
		}
		if info.ModTime().Before(before) {
			if err := root.RemoveAll(entry.Name()); err != nil {
				failed = Unavailable()
				continue
			}
			changed = true
		}
	}
	if changed {
		return errors.Join(failed, dir.Sync())
	}
	return failed
}

func checkpointFileName(name string) bool {
	digest, ok := strings.CutSuffix(name, ".json")
	if !ok || len(digest) != 64 {
		return false
	}
	_, err := hex.DecodeString(digest)
	return err == nil
}
