package assistpatch

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/oberthci/oberth/internal/sourcecontract"
)

type Snapshot map[string]Stamp
type inventory struct {
	ctx     context.Context
	root    string
	files   Snapshot
	entries int
	before  *Snapshot
	policy  SourcePolicy
}

// SnapshotRoot hashes source files and guarded Git metadata without retaining bodies.
// The hold owner separately saves the index for restoration after quiescing writers.
func SnapshotRoot(ctx context.Context, root string) (Snapshot, error) {
	inv := inventory{ctx: ctx, root: root, files: Snapshot{}}
	return inv.snapshot()
}
func (i *inventory) snapshot() (Snapshot, error) {
	// The source inventory excludes the separately bounded .git entry.
	err := walkInventory(i.ctx, i.root, MaxInventory+MaxFiles+1, i.visit)
	return i.files, err
}
func (i *inventory) visit(p string, d fs.DirEntry, err error) error {
	if err != nil {
		return Unavailable()
	}
	if i.ctx.Err() != nil {
		return i.ctx.Err()
	}
	if p == i.root {
		return nil
	}
	name, err := filepath.Rel(i.root, p)
	if err != nil {
		return Unavailable()
	}
	name = filepath.ToSlash(name)
	if name == ".git" {
		s, err := gitMetadataStamp(i.ctx, p)
		if err != nil {
			return err
		}
		i.files[name] = s
		if d.IsDir() {
			return filepath.SkipDir
		}
		return nil
	}
	i.entries++
	if i.entries > MaxInventory+MaxFiles {
		return Refuse("assist inventory too large")
	}
	if d.IsDir() {
		return nil
	}
	if !validPath(name) {
		return Refuse("patch path unsupported")
	}
	s, err := i.stamp(p, name, d)
	if err == nil {
		i.files[name] = s
	}
	return err
}
func (i *inventory) stamp(p, name string, d fs.DirEntry) (Stamp, error) {
	info, err := d.Info()
	if err != nil {
		return Stamp{}, Unavailable()
	}
	if i.before != nil && !i.policy.skip(name) {
		old := (*i.before)[name]
		if old.Size != info.Size() {
			if err := fileBounds(name, max(old.Size, info.Size())); err != nil {
				return Stamp{}, err
			}
		}
	}
	return fileStamp(i.ctx, p, info)
}
func fileStamp(ctx context.Context, p string, info fs.FileInfo) (Stamp, error) {
	s := Stamp{Size: info.Size(), Exec: info.Mode()&0111 != 0, Special: !info.Mode().IsRegular()}
	if info.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(p)
		if err != nil {
			return s, Unavailable()
		}
		s.Digest = sourcecontract.Digest([]byte(target))
	}
	if s.Special {
		return s, nil
	}
	f, err := regularSourceFile(os.OpenFile(p, sourceReadFlags, 0))
	if err != nil {
		return s, Unavailable()
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(&contextReader{ctx: ctx, r: f}, s.Size+1))
	closeErr := f.Close()
	if err != nil || closeErr != nil || n != s.Size {
		return s, Unavailable()
	}
	s.Digest = hex.EncodeToString(h.Sum(nil))
	return s, nil
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r *contextReader) Read(p []byte) (int, error) {
	if r.ctx.Err() != nil {
		return 0, r.ctx.Err()
	}
	return r.r.Read(p)
}

type SourcePolicy struct {
	Ignores        map[string][]byte
	IgnoredTracked []string
	Tracked        []string
	Excludes       []string
}

func CollectSource(ctx context.Context, root string, before Snapshot, policy SourcePolicy) (Capture, error) {
	inv := inventory{ctx: ctx, root: root, files: Snapshot{}, before: &before, policy: policy}
	now, err := inv.snapshot()
	if err != nil {
		return Capture{}, err
	}
	if before[".git"] != now[".git"] {
		return Capture{}, Refuse(GitMetadataReason)
	}
	out := Capture{Changes: map[string]Change{}}
	total := 0
	for _, p := range changedPaths(before, now) {
		if p == ".oberth" || strings.HasPrefix(p, ".oberth/") {
			return Capture{}, Refuse("patch includes .oberth files")
		}
		if policy.skip(p) {
			continue
		}
		if err := countBounds(p, len(out.Changes)+1); err != nil {
			return Capture{}, err
		}
		if err := fileBounds(p, max(before[p].Size, now[p].Size)); err != nil {
			return Capture{}, err
		}
		if err := totalBounds(p, total+int(now[p].Size)); err != nil {
			return Capture{}, err
		}
		f, err := collectFile(ctx, sourceFile{disk: filepath.Join(root, filepath.FromSlash(p)), name: p}, before[p], now[p])
		if err != nil {
			return Capture{}, err
		}
		total += len(f.Data)
		out.Changes[p] = Change{Before: before[p], File: f}
	}
	return out, nil
}
func changedPaths(before, now Snapshot) []string {
	paths := map[string]bool{}
	for p, s := range before {
		if now[p] != s {
			paths[p] = true
		}
	}
	for p, s := range now {
		if before[p] != s {
			paths[p] = true
		}
	}
	return Paths(paths)
}
func (p SourcePolicy) skip(name string) bool {
	// Output declarations describe generated files; they cannot hide C's source.
	if slices.Contains(p.Tracked, name) {
		return false
	}
	return excluded(name, p.Excludes) || !slices.Contains(p.IgnoredTracked, name) && ignored(name, p.Ignores)
}

type sourceFile struct{ disk, name string }

func collectFile(ctx context.Context, p sourceFile, old, current Stamp) (File, error) {
	if old.Special || current.Special {
		return File{}, Refuse("patch file type unsupported")
	}
	f := File{Deleted: current.Digest == "", Exec: current.Exec}
	if f.Deleted {
		return f, nil
	}
	if ctx.Err() != nil {
		return f, ctx.Err()
	}
	data, err := readSourceFile(p)
	if err != nil {
		return f, err
	}
	f.Data = data
	if f.Stamp() != current {
		return f, Unavailable()
	}
	return f, nil
}
func readSourceFile(p sourceFile) ([]byte, error) {
	file, err := regularSourceFile(os.OpenFile(p.disk, sourceReadFlags, 0))
	if err != nil {
		return nil, Unavailable()
	}
	data, err := readBoundedFile(file, p.name)
	closeErr := file.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, Unavailable()
	}
	return data, nil
}

const sourceReadFlags = os.O_RDONLY | syscall.O_NOFOLLOW | syscall.O_NONBLOCK

// Recheck the opened descriptor: an earlier stat cannot rule out replacement.
func regularSourceFile(file *os.File, err error) (*os.File, error) {
	if err != nil {
		return nil, Unavailable()
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		_ = file.Close()
		return nil, Refuse("patch file type unsupported")
	}
	return file, nil
}

func text(b []byte) bool { return utf8.Valid(b) && bytes.IndexByte(b, 0) < 0 }

// Rehydrate verifies delivered files against both the entry snapshot and current bytes.
func Rehydrate(ctx context.Context, root string, entry Snapshot, m Manifest) (map[string]File, error) {
	out := map[string]File{}
	total := 0
	for p, s := range m.Files {
		if !validPath(p) || entry[p] != s {
			return nil, Unavailable()
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		f, err := deliveredFile(filepath.Join(root, p), s)
		if err != nil {
			return nil, err
		}
		total += len(f.Data)
		if total > MaxBytes {
			return nil, Unavailable()
		}
		out[p] = f
	}
	return out, nil
}
func deliveredFile(p string, s Stamp) (File, error) {
	f := File{Deleted: s.Digest == "", Exec: s.Exec}
	info, err := os.Lstat(p)
	if f.Deleted {
		if !os.IsNotExist(err) {
			return f, Unavailable()
		}
		return f, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > MaxFile {
		return f, Unavailable()
	}
	f.Data, err = readSourceFile(sourceFile{disk: p, name: filepath.Base(p)})
	if err != nil || f.Stamp() != s {
		return File{}, Unavailable()
	}
	return f, nil
}
func excluded(p string, paths []string) bool {
	for _, x := range paths {
		if p == x || strings.HasPrefix(p, x+"/") {
			return true
		}
	}
	return false
}
