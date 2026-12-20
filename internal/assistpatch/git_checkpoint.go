package assistpatch

import (
	"archive/tar"
	"context"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// Bound the on-disk checkpoint, including headers, above the source archive limit.
const maxGitCheckpoint = 1 << 30

// GitCheckpoint retains the complete pre-inspection .git in an unlinked file.
// Its stamp is the preview's: index refreshes and timestamps are not changes.
type GitCheckpoint struct {
	file  *os.File
	stamp Stamp
}

func CheckpointGit(ctx context.Context, root string) (*GitCheckpoint, error) {
	path := filepath.Join(root, ".git")
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		return &GitCheckpoint{}, nil
	} else if err != nil {
		return nil, Unavailable()
	}
	f, err := os.CreateTemp(root, ".oberth-git-")
	if err != nil {
		return nil, Unavailable()
	}
	if err := os.Remove(f.Name()); err != nil {
		_ = f.Close()
		return nil, Unavailable()
	}
	if err := archiveGitCheckpoint(ctx, path, f); err != nil {
		_ = f.Close()
		return nil, err
	}
	stamp, err := gitMetadataStamp(ctx, path)
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return &GitCheckpoint{file: f, stamp: stamp}, nil
}

func (c *GitCheckpoint) Close() {
	if c.file != nil {
		_ = c.file.Close()
	}
}

func (c *GitCheckpoint) Restore(ctx context.Context, root string, beforeReplace func(context.Context) error) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	path := filepath.Join(root, ".git")
	if c.file == nil {
		if _, err := os.Lstat(path); os.IsNotExist(err) {
			return false, nil
		}
	} else if stamp, err := gitMetadataStamp(ctx, path); err == nil && stamp == c.stamp {
		return false, nil
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if beforeReplace != nil {
		if err := beforeReplace(ctx); err != nil {
			return false, err
		}
	}
	if c.file == nil {
		return true, os.RemoveAll(path)
	}
	return true, c.replace(ctx, root)
}

func archiveGitCheckpoint(ctx context.Context, path string, out io.Writer) error {
	a := gitCheckpointArchive{ctx: ctx, root: path, out: tar.NewWriter(out), left: maxGitCheckpoint}
	err := walkInventory(ctx, path, MaxInventory-1, a.add)
	if err != nil || a.out.Close() != nil {
		return Unavailable()
	}
	return nil
}

type gitCheckpointArchive struct {
	ctx  context.Context
	root string
	out  *tar.Writer
	left int64
}

func (a *gitCheckpointArchive) add(path string, d fs.DirEntry, err error) error {
	if err != nil || a.ctx.Err() != nil {
		return Unavailable()
	}
	rel, err := filepath.Rel(a.root, path)
	if err != nil || rel == "." && !d.IsDir() {
		return Unavailable()
	}
	info, err := d.Info()
	if err != nil || !info.IsDir() && !info.Mode().IsRegular() {
		return Unavailable()
	}
	return a.write(path, rel, info)
}

func (a *gitCheckpointArchive) write(path, rel string, info fs.FileInfo) error {
	entry, err := tar.FileInfoHeader(info, "")
	if err != nil {
		return err
	}
	header := &tar.Header{Name: rel, Mode: entry.Mode, Typeflag: entry.Typeflag, Size: entry.Size, ModTime: info.ModTime()}
	// Include block padding and room for extended path headers in the bound.
	a.left -= int64(2048 + 4*len(rel))
	if header.Size > a.left {
		return Unavailable()
	}
	a.left -= header.Size
	if err := a.out.WriteHeader(header); err != nil || info.IsDir() {
		return err
	}
	return appendGitFile(a.ctx, a.out, path, info.Size())
}

func appendGitFile(ctx context.Context, out io.Writer, path string, size int64) error {
	f, err := regularSourceFile(os.OpenFile(path, sourceReadFlags, 0))
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.CopyN(out, &contextReader{ctx: ctx, r: f}, size)
	return err
}

func (c *GitCheckpoint) replace(ctx context.Context, root string) error {
	if _, err := c.file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(root, ".oberth-git-")
	if err != nil {
		return err
	}
	keepStage := false
	defer func() {
		if !keepStage {
			_ = removeGitStage(stage)
		}
	}()
	restored := filepath.Join(stage, "restored")
	if err := unpackGitCheckpoint(ctx, tar.NewReader(c.file), restored); err != nil {
		return err
	}
	parent, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer parent.Close()
	previous := filepath.Base(stage) + "/previous"
	moved := parent.Rename(".git", previous)
	if moved != nil && !os.IsNotExist(moved) {
		return moved
	}
	if err := parent.Rename(filepath.Base(stage)+"/restored", ".git"); err != nil {
		if moved == nil && parent.Rename(previous, ".git") != nil {
			// Leave the old tree available if the filesystem no longer permits rename.
			keepStage = true
		}
		return err
	}
	err = removeGitStage(stage)
	keepStage = true
	return err
}

func removeGitStage(stage string) error {
	if err := os.RemoveAll(stage); err == nil {
		return nil
	}
	// The discarded tree may contain read-only directories. Reclaim their
	// write permission only after the stage is no longer the live .git.
	err := filepath.WalkDir(stage, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			return os.Chmod(path, 0700)
		}
		return err
	})
	if err != nil {
		return err
	}
	return os.RemoveAll(stage)
}

func unpackGitCheckpoint(ctx context.Context, tr *tar.Reader, dir string) error {
	type directory struct {
		path string
		mode fs.FileMode
	}
	var dirs []directory
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil || ctx.Err() != nil || !filepath.IsLocal(h.Name) {
			return Unavailable()
		}
		p := filepath.Join(dir, h.Name)
		if h.Typeflag == tar.TypeDir {
			if err := os.Mkdir(p, 0700); err != nil {
				return err
			}
			dirs = append(dirs, directory{p, h.FileInfo().Mode()})
		} else if err := restoreGitCheckpointFile(ctx, tr, p, h); err != nil {
			return err
		}
	}
	for i := len(dirs) - 1; i >= 0; i-- {
		if err := os.Chmod(dirs[i].path, dirs[i].mode); err != nil {
			return err
		}
	}
	return nil
}

func restoreGitCheckpointFile(ctx context.Context, tr *tar.Reader, p string, h *tar.Header) error {
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, writeErr := io.Copy(f, &contextReader{ctx: ctx, r: tr})
	chmodErr := f.Chmod(h.FileInfo().Mode())
	closeErr := f.Close()
	if writeErr != nil || chmodErr != nil || closeErr != nil {
		return Unavailable()
	}
	return os.Chtimes(p, h.ModTime, h.ModTime)
}
