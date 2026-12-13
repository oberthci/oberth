package assistpatch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"path/filepath"
)

// GitMetadataReason refuses an unreviewable change to the held Git repository.
const GitMetadataReason = "git metadata changed in hold"

// gitMetadataStamp covers the complete tree, including objects and refs, except
// the index and its lock, which the hold owner restores after quiescing writers.
// Config includes can name arbitrary files, so other exclusions leave gaps.
// Only hashes and modes are retained; metadata never enters the source patch.
func gitMetadataStamp(ctx context.Context, root string) (Stamp, error) {
	h := sha256.New()
	entries := 0
	err := walkInventory(ctx, root, MaxInventory-1, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return Unavailable()
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		entries++
		if entries > MaxInventory {
			return Refuse("assist inventory too large")
		}
		name, err := filepath.Rel(root, p)
		if err != nil {
			return Unavailable()
		}
		if restoredGitMetadata(name) {
			return skipRestoredMetadata(d)
		}
		info, err := d.Info()
		if err != nil {
			return Unavailable()
		}
		if d.IsDir() {
			_, _ = fmt.Fprintf(h, "%q:dir:%o\n", filepath.ToSlash(name), info.Mode())
			return nil
		}
		s, err := fileStamp(ctx, p, info)
		if err != nil {
			return err
		}
		// Linked or special metadata could hide config outside this tree.
		if s.Special || p == root {
			return Refuse("git metadata unsupported")
		}
		_, _ = fmt.Fprintf(h, "%q:%s:%d:%o\n", filepath.ToSlash(name), s.Digest, s.Size, info.Mode())
		return nil
	})
	return Stamp{Digest: hex.EncodeToString(h.Sum(nil))}, err
}

func restoredGitMetadata(name string) bool { return name == "index" || name == "index.lock" }

func skipRestoredMetadata(d fs.DirEntry) error {
	if d.IsDir() {
		return filepath.SkipDir
	}
	return nil
}
