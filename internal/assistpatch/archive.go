package assistpatch

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"strings"
)

type Base struct {
	Files          map[string]File
	Ignores        map[string][]byte
	IgnoredTracked []string
	Tracked        []string
}

type baseReader struct {
	wanted                    map[string]bool
	base                      map[string]File
	ignores                   map[string][]byte
	count, total, ignoreBytes int
}

// ReadBase checks C's tree types before retaining candidate blobs and ignore rules.
// The server supplies the tree; the delivered archive omits links and gitlinks.
func ReadBase(ctx context.Context, r io.Reader, wanted map[string]bool, tree map[string]int64) (Base, error) {
	if err := checkTreeTypes(wanted, tree); err != nil {
		return Base{}, err
	}
	gz, err := gzip.NewReader(r)
	if err != nil {
		return Base{}, Unavailable(err)
	}
	defer gz.Close()
	tr := tar.NewReader(&contextReader{ctx: ctx, r: gz})
	reader := baseReader{wanted: wanted, base: map[string]File{}, ignores: map[string][]byte{}}
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return Base{}, Unavailable(err)
		}
		if err = reader.entry(h, tr); err != nil {
			return Base{}, err
		}
	}
	return reader.finish(ctx, tree)
}
func (r *baseReader) finish(ctx context.Context, tree map[string]int64) (Base, error) {
	if err := ctx.Err(); err != nil {
		return Base{}, err
	}
	base := Base{Files: r.base, Ignores: r.ignores}
	for p := range r.wanted {
		if mode := tree[p]; mode == 0100644 || mode == 0100755 {
			if _, ok := base.Files[p]; !ok {
				return Base{}, Unavailable()
			}
		}
	}
	matchers := ignoreMatchers{}
	for _, p := range Paths(tree) {
		if err := ctx.Err(); err != nil {
			return Base{}, err
		}
		base.Tracked = append(base.Tracked, p)
		if matchers.ignored(p, base.Ignores) {
			base.IgnoredTracked = append(base.IgnoredTracked, p)
		}
	}
	if err := ctx.Err(); err != nil {
		return Base{}, err
	}
	return base, nil
}
func checkTreeTypes(wanted map[string]bool, tree map[string]int64) error {
	if tree == nil || len(tree) > MaxInventory {
		return Unavailable()
	}
	for p, mode := range tree {
		if mode == 0100644 || mode == 0100755 {
			continue
		}
		for candidate := range wanted {
			if candidate == p || strings.HasPrefix(candidate, p+"/") || strings.HasPrefix(p, candidate+"/") {
				return Refuse("patch file type unsupported")
			}
		}
	}
	return nil
}
func (r *baseReader) entry(h *tar.Header, tr io.Reader) error {
	p := strings.TrimPrefix(h.Name, "./")
	if p == ".git" || strings.HasPrefix(p, ".git/") || h.Typeflag == tar.TypeDir {
		return nil
	}
	r.count++
	if r.count > MaxInventory {
		return Refuse("assist inventory too large")
	}
	ignore := p == ".gitignore" || strings.HasSuffix(p, "/.gitignore")
	if !r.wanted[p] && !ignore {
		return nil
	}
	if err := r.checkEntry(p, h); err != nil {
		return err
	}
	b, err := io.ReadAll(io.LimitReader(tr, MaxFile+1))
	if err != nil || int64(len(b)) != h.Size {
		return Unavailable()
	}
	return r.keep(h, b, ignore)
}
func (r *baseReader) checkEntry(p string, h *tar.Header) error {
	if err := fileBounds(p, h.Size); err != nil {
		return err
	}
	if r.wanted[p] {
		if err := totalBounds(p, r.total+int(h.Size)); err != nil {
			return err
		}
	}
	if !validBaseHeader(p, h) {
		return Refuse("patch file type unsupported")
	}
	return nil
}

func (r *baseReader) keep(h *tar.Header, b []byte, ignore bool) error {
	p := strings.TrimPrefix(h.Name, "./")
	if r.wanted[p] {
		r.total += len(b)
		r.base[p] = File{Data: b, Exec: h.Mode&0111 != 0}
	}
	if ignore {
		r.ignoreBytes += len(b)
		if r.ignoreBytes > MaxManifest/2 {
			return Refuse("assist ignore rules too large")
		}
		r.ignores[p] = b
	}
	return nil
}

// Rewrite streams C+overlay. Only the receiver's workspace sees these bytes.
func Rewrite(ctx context.Context, r io.ReadCloser, overlay map[string]File) io.ReadCloser {
	reader, writer := io.Pipe()
	go func() { err := rewrite(ctx, writer, r, overlay); _ = r.Close(); _ = writer.CloseWithError(err) }()
	return reader
}
func rewrite(ctx context.Context, w io.Writer, r io.Reader, overlay map[string]File) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return Unavailable()
	}
	defer gz.Close()
	tr := tar.NewReader(&contextReader{ctx: ctx, r: gz})
	out := gzip.NewWriter(w)
	tw := tar.NewWriter(out)
	if err = copyBase(tw, tr, overlay); err != nil {
		return err
	}
	if err = writeOverlay(tw, overlay); err != nil {
		return err
	}
	return errors.Join(tw.Close(), out.Close())
}
func copyBase(tw *tar.Writer, tr *tar.Reader, overlay map[string]File) error {
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if _, changed := overlay[strings.TrimPrefix(h.Name, "./")]; changed {
			continue
		}
		if err = tw.WriteHeader(h); err != nil {
			return err
		}
		if _, err = io.Copy(tw, tr); err != nil {
			return err
		}
	}
}
func writeOverlay(tw *tar.Writer, overlay map[string]File) error {
	for _, p := range Paths(overlay) {
		f := overlay[p]
		if f.Deleted {
			continue
		}
		mode := int64(0444)
		if f.Exec {
			mode = 0555
		}
		if err := tw.WriteHeader(&tar.Header{Name: p, Mode: mode, Size: int64(len(f.Data)), Typeflag: tar.TypeReg}); err != nil {
			return err
		}
		if _, err := tw.Write(f.Data); err != nil {
			return err
		}
	}
	return nil
}

func validBaseHeader(p string, h *tar.Header) bool {
	return validPath(p) && h.Typeflag == tar.TypeReg && h.Size >= 0
}
