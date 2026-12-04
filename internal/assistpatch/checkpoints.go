package assistpatch

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"

	"github.com/oberthci/oberth/internal/sourcecontract"
)

// Checkpoints keeps private, bounded write-ahead patch bytes beside server state.
// Each run retains the durable head and one candidate, so a failed metadata
// transaction cannot destroy the prior head. Metadata alone authorizes recovery.
type Checkpoints struct {
	directory string
	mu        sync.Mutex
}

func NewCheckpoints(directory string) *Checkpoints { return &Checkpoints{directory: directory} }

func checkpointName(run string) string { return sourcecontract.Digest([]byte(run)) + ".json" }

func (c *Checkpoints) Load(ctx context.Context, run, chain string) (Recovery, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return Recovery{}, err
	}
	records, err := c.read(run)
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

func (c *Checkpoints) Save(ctx context.Context, before string, r Recovery) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := c.ensureDirectory(); err != nil {
		return err
	}
	body, err := c.candidate(before, r)
	if err != nil {
		return err
	}
	name := checkpointName(r.Manifest.Run)
	if err = c.capacity(name, len(body)); err != nil {
		return err
	}
	return c.replace(ctx, name, body)
}

func (c *Checkpoints) read(run string) ([]Recovery, error) {
	return c.readFile(checkpointName(run))
}

func (c *Checkpoints) readFile(name string) ([]Recovery, error) {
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
	if !safeCheckpointState(info, false) || info.Size() > 2*MaxWire {
		return nil, Unavailable()
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	body, err := io.ReadAll(io.LimitReader(f, 2*MaxWire+1))
	var records []Recovery
	if err != nil || len(body) > 2*MaxWire || json.Unmarshal(body, &records) != nil || len(records) > 2 {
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
	if total > GlobalBytes || count > 256 {
		return Refuse("assist checkpoint limit reached")
	}
	return nil
}

func (c *Checkpoints) privateDirectory() bool {
	info, err := os.Lstat(c.directory)
	return err == nil && safeCheckpointState(info, true)
}

// Match server state on volumes that add access for the server's own Pod group.
// New directories and files still use 0700 and 0600 respectively.
func safeCheckpointState(info os.FileInfo, directory bool) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) {
		return false
	}
	if info.Mode().Perm()&0070 != 0 && stat.Gid != uint32(os.Getegid()) {
		return false
	}
	if directory {
		return info.IsDir() && info.Mode().Perm()&0007 == 0
	}
	return info.Mode().IsRegular() && info.Mode().Perm()&0017 == 0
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

func (c *Checkpoints) Drop(run string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, err := os.Lstat(c.directory)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || !c.privateDirectory() {
		return Unavailable()
	}
	err = os.Remove(filepath.Join(c.directory, checkpointName(run)))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return Unavailable()
	}
	return syncCheckpointDirectory(c.directory)
}

func (c *Checkpoints) candidate(before string, r Recovery) ([]byte, error) {
	records, err := c.read(r.Manifest.Run)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, Unavailable()
	}
	next := []Recovery{}
	for _, old := range records {
		if old.Manifest.Chain == before && before != r.Manifest.Chain {
			next = append(next, old)
		}
	}
	next = append(next, r)
	body, err := json.Marshal(next)
	if err != nil || len(next) > 2 || len(body) > 2*MaxWire {
		return nil, Unavailable()
	}
	return body, nil
}
