package assistpatch

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/oberthci/oberth/internal/serverstate"
	"github.com/oberthci/oberth/internal/sourcecontract"
)

const checkpointBytesLimit = 4 * MaxWire // Two source heads plus bounded export snapshots.

// Checkpoints keeps private, bounded write-ahead patch bytes beside server state.
// Each run retains the durable head and one candidate, so a failed metadata
// transaction cannot destroy the prior head. Metadata alone authorizes recovery.
type Checkpoints struct {
	directory  string
	mu         sync.Mutex
	sweepAfter string
	freeSpace  func(string) (checkpointSpace, error)
}

func NewCheckpoints(directory string) *Checkpoints {
	return &Checkpoints{directory: directory, freeSpace: checkpointFreeSpace}
}

// CheckpointName identifies a run without trusting the checkpoint contents.
func CheckpointName(run string) string { return sourcecontract.Digest([]byte(run)) + ".json" }

func (c *Checkpoints) Load(ctx context.Context, run, chain string) (Recovery, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return Recovery{}, err
	}
	records, err := c.read(ctx, run)
	if err != nil {
		return Recovery{}, Unavailable()
	}
	for _, r := range records {
		if r.Manifest.Run == run && r.Manifest.Chain == chain {
			return r, nil
		}
	}
	return Recovery{}, Unavailable()
}

// Format selects only the target chain's recorded encoding. Its caller must
// still reproduce and verify the sealed chain, patch digest and size.
func (c *Checkpoints) Format(ctx context.Context, run, chain string) (PatchFormat, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	records, err := c.read(ctx, run)
	if err != nil {
		return 0, Unavailable()
	}
	for _, r := range records {
		if r.Manifest.Run != run {
			continue
		}
		if r.Manifest.Chain == chain {
			return r.Manifest.PatchFormat, nil
		}
		if format, ok := r.SealedFormats[chain]; ok {
			return format, nil
		}
	}
	return 0, Unavailable()
}

// Save protects all existing owners when no terminal ownership lookup is available.
func (c *Checkpoints) Save(ctx context.Context, before string, r Recovery) error {
	return c.SaveRetaining(ctx, before, r, nil)
}

// SaveRetaining prioritizes live repairs. A nonzero finish time authorizes
// eviction of an ended run; unknown or live owners remain untouched. The lookup
// returns a release function for its nonblocking operation gate. Removal keeps
// that gate through directory sync; discovery releases it immediately.
func (c *Checkpoints) SaveRetaining(ctx context.Context, before string, r Recovery, ended func(context.Context, string) (time.Time, func(), error)) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := c.ensureDirectory(); err != nil {
		return err
	}
	body, err := c.candidate(ctx, before, r)
	if err != nil {
		return err
	}
	name := CheckpointName(r.Manifest.Run)
	if err := c.reclaimEnded(ctx, name, len(body), ended); err != nil {
		return err
	}
	return c.replace(ctx, name, body)
}

func (c *Checkpoints) read(ctx context.Context, run string) ([]Recovery, error) {
	body, err := c.checkpointBytes(ctx, CheckpointName(run))
	if err != nil {
		return nil, err
	}
	return decodeCheckpoint(body)
}

// I/O failures retain bytes; invalid contents cannot authorize recovery.
func (c *Checkpoints) checkpointBytes(ctx context.Context, name string) ([]byte, error) {
	if !c.privateDirectory() {
		return nil, os.ErrNotExist
	}
	root, err := os.OpenRoot(c.directory)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !serverstate.Safe(info, false) {
		return nil, Unavailable()
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(&contextReader{ctx: ctx, r: f}, checkpointBytesLimit+1))
}

func decodeCheckpoint(body []byte) ([]Recovery, error) {
	var records []Recovery
	if len(body) > checkpointBytesLimit || json.Unmarshal(body, &records) != nil || len(records) > 2 {
		return nil, Unavailable()
	}
	return records, nil
}

func (c *Checkpoints) capacity(name string, size int) error {
	entries, err := os.ReadDir(c.directory)
	if err != nil {
		return Unavailable()
	}
	total, count := int64(size), 1
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			return Unavailable()
		}
		// A crash can leave an unpublished temporary file. No metadata can
		// authorize it, and this single owner has no concurrent writer here.
		if strings.HasPrefix(entry.Name(), ".checkpoint-") {
			if err = os.Remove(filepath.Join(c.directory, entry.Name())); err != nil {
				return Unavailable()
			}
			continue
		}
		total += info.Size()
		if entry.Name() != name {
			count++
		}
	}
	if count > 256 {
		return checkpointLimit()
	}
	if total > GlobalBytes {
		return checkpointLimit()
	}
	return nil
}

func (c *Checkpoints) privateDirectory() bool {
	info, err := os.Lstat(c.directory)
	return err == nil && serverstate.Safe(info, true)
}

func (c *Checkpoints) ensureDirectory() error {
	err := os.Mkdir(c.directory, 0700)
	if err != nil && !errors.Is(err, os.ErrExist) || !c.privateDirectory() {
		return Unavailable()
	}
	// Sync the parent even on retry: the preceding attempt may have created
	// the checkpoint directory but failed before syncing its directory entry.
	return syncCheckpointDirectory(filepath.Dir(c.directory))
}

func (c *Checkpoints) replace(ctx context.Context, name string, body []byte) error {
	f, err := os.CreateTemp(c.directory, ".checkpoint-")
	if err != nil {
		return Unavailable()
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = f.Write(body)
	if err == nil {
		err = f.Sync()
	}
	closed := f.Close()
	if err != nil || closed != nil || ctx.Err() != nil {
		return Unavailable()
	}
	if err = os.Rename(f.Name(), filepath.Join(c.directory, name)); err != nil {
		return Unavailable()
	}
	return syncCheckpointDirectory(c.directory)
}

func syncCheckpointDirectory(directory string) error {
	dir, err := os.Open(directory)
	if err != nil {
		return Unavailable()
	}
	defer dir.Close()
	if err = dir.Sync(); err != nil {
		return Unavailable()
	}
	return nil
}

// Exists checks durable custody without loading any patch bodies.
func (c *Checkpoints) Exists(run string) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	info, err := os.Lstat(filepath.Join(c.directory, CheckpointName(run)))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil || !c.privateDirectory() || !serverstate.Safe(info, false) {
		return false, Unavailable()
	}
	return true, nil
}

func (c *Checkpoints) Drop(run string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	// Absence needs no mutation or directory sync, including on an unhealthy
	// volume. Ordinary runs must never depend on checkpoint storage health.
	path := filepath.Join(c.directory, CheckpointName(run))
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return Unavailable()
	}
	if !c.privateDirectory() {
		return Unavailable()
	}
	if err := os.Remove(path); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return Unavailable()
	}
	return syncCheckpointDirectory(c.directory)
}

func (c *Checkpoints) candidate(ctx context.Context, before string, r Recovery) ([]byte, error) {
	records, err := c.read(ctx, r.Manifest.Run)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, Unavailable()
	}
	next := []Recovery{}
	// Only the durable predecessor may carry history into the candidate. A failed
	// write-ahead candidate cannot donate formats or accumulate extra records.
	r.SealedFormats = nil
	for _, old := range records {
		if old.Manifest.Chain == before {
			inheritExportRestriction(&r, old)
			if before != r.Manifest.Chain {
				next = append(next, old)
			}
			r.SealedFormats = checkpointFormats(records, old)
			if before != r.Manifest.Chain {
				r.SealedFormats = recordFormat(r.SealedFormats, old.Manifest.Chain, old.Manifest.PatchFormat)
			}
		}
	}
	next = append(next, r)
	body, err := json.Marshal(next)
	if err != nil || len(next) > 2 || len(body) > checkpointBytesLimit {
		return nil, Unavailable()
	}
	return body, nil
}

// A pre-index checkpoint may still retain its predecessor's full record.
// Preserve that format only when the committed head proves the chain link.
func checkpointFormats(records []Recovery, head Recovery) map[string]PatchFormat {
	formats := head.SealedFormats
	for _, prior := range records {
		if foldChain(prior.Manifest.Chain, head.Manifest.Version, head.Manifest.Patch) == head.Manifest.Chain {
			formats = recordFormat(formats, prior.Manifest.Chain, prior.Manifest.PatchFormat)
		}
	}
	return formats
}

func recordFormat(prior map[string]PatchFormat, chain string, format PatchFormat) map[string]PatchFormat {
	formats := maps.Clone(prior)
	if formats == nil {
		formats = map[string]PatchFormat{}
	}
	formats[chain] = format
	return formats
}
