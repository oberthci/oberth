package assistpatch

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/oberthci/oberth/internal/sourcecontract"
)

// CheckoutTarget names an empty private directory, the commit that its HEAD must
// hold and the most bytes that its archive may unpack.
type CheckoutTarget struct {
	Dir, Commit string
	MaxBytes    int64
}

// UnpackCheckout extracts a delivered main archive. Source delivery writes
// regular files only, including Git metadata.
func UnpackCheckout(ctx context.Context, body io.Reader, to CheckoutTarget) error {
	z, err := gzip.NewReader(body)
	if err != nil {
		return Unavailable(err)
	}
	defer z.Close()
	bounded := &io.LimitedReader{R: &contextReader{ctx: ctx, r: z}, N: to.MaxBytes + 1}
	if err = unpackCheckoutFiles(ctx, tar.NewReader(bounded), to.Dir); err != nil {
		return err
	}
	n, err := io.Copy(io.Discard, bounded)
	if err != nil || n != 0 || bounded.N == 0 {
		return Unavailable(err)
	}
	head, err := checkoutHEAD(to.Dir, len(to.Commit)+2)
	if err != nil || string(head) != to.Commit+"\n" {
		return Refuse("fix checkout HEAD mismatch")
	}
	info, err := os.Stat(filepath.Join(to.Dir, ".git", "index"))
	if err != nil || !info.Mode().IsRegular() {
		return Refuse("fix checkout index unavailable")
	}
	return nil
}

func unpackCheckoutFiles(ctx context.Context, tr *tar.Reader, dir string) error {
	for i := 0; ; i++ {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil || i >= MaxInventory+sourcecontract.MaxRefs+16 || !checkoutFile(h) {
			return Unavailable(err)
		}
		path := filepath.Join(dir, h.Name)
		if err = os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			return err
		}
		if err = restoreGitCheckpointFile(ctx, tr, path, h); err != nil {
			return err
		}
	}
}

func checkoutFile(h *tar.Header) bool {
	return h.Typeflag == tar.TypeReg && (h.Mode == 0444 || h.Mode == 0555) &&
		sourcecontract.ValidateFilePath(strings.ReplaceAll(strings.TrimPrefix(h.Name, ".git/"), "\\", "_")) == nil
}

func checkoutHEAD(dir string, limit int) ([]byte, error) {
	file, err := os.Open(filepath.Join(dir, ".git", "HEAD"))
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(io.LimitReader(file, int64(limit)))
}
