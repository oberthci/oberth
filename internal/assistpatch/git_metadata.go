package assistpatch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// GitMetadataReason refuses an unreviewable change to the held Git repository.
const GitMetadataReason = "git metadata changed in hold"

// gitMetadataStamp covers the complete tree, including objects and refs, with
// semantic index entries so Git's stat/cache refreshes do not invalidate holds.
// Config includes can name arbitrary files, so other exclusions leave gaps.
// Only hashes and modes are retained; metadata never enters the source patch.
func gitMetadataStamp(ctx context.Context, root string) (Stamp, error) {
	h := sha256.New()
	entries := 0
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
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
		info, err := d.Info()
		if err != nil {
			return Unavailable()
		}
		if d.IsDir() {
			_, _ = fmt.Fprintf(h, "%q:dir:%o\n", filepath.ToSlash(name), info.Mode())
			return nil
		}
		s, err := gitMetadataFile(ctx, p, d, name == "index")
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

func gitMetadataFile(ctx context.Context, path string, d fs.DirEntry, index bool) (Stamp, error) {
	if !index || !d.Type().IsRegular() {
		return fileStamp(ctx, path, d)
	}
	digest, err := gitIndexFile(ctx, path)
	return Stamp{Digest: digest}, err
}

func gitIndexFile(ctx context.Context, path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", Unavailable()
	}
	data, readErr := io.ReadAll(&contextReader{ctx: ctx, r: io.LimitReader(f, (64<<20)+1)})
	closeErr := f.Close()
	if readErr != nil || closeErr != nil {
		return "", Unavailable()
	}
	if len(data) > 64<<20 {
		return "", Refuse(GitMetadataReason)
	}
	return gitIndexDigest(data)
}
