package argojob

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"time"
)

type holdInputSnapshot struct {
	name, path string
	digest     [sha256.Size]byte
}

func (o *holdOwner) captureInputs(ctx context.Context) {
	o.inputs, o.inputErr = nil, nil
	raw := o.runtime.env("OBERTH_HOLD_INPUTS")
	if raw == "" {
		return
	}
	var inputs map[string]string
	if json.Unmarshal([]byte(raw), &inputs) != nil {
		o.inputErr = errors.New("input artifact inventory unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(ctx, min(o.remainingLocked(), 30*time.Second))
	defer cancel()
	names := make([]string, 0, len(inputs))
	for name := range inputs {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		path := inputs[name]
		if name == "" || !filepath.IsAbs(path) || filepath.Clean(path) != path {
			o.inputErr = errors.New("input artifact inventory unavailable")
			return
		}
		digest, err := holdArtifactDigest(ctx, path)
		if ctx.Err() != nil {
			o.inputErr = ctx.Err()
			return
		}
		if err != nil {
			o.inputErr = fmt.Errorf("input artifact %s could not be recorded", name)
			return
		}
		o.inputs = append(o.inputs, holdInputSnapshot{name: name, path: path, digest: digest})
	}
}

func (o *holdOwner) checkInputs(ctx context.Context) *holdFrame {
	if refusal := inputScanContextRefusal(o.inputErr); refusal != nil {
		return refusal
	}
	if o.inputErr != nil {
		return &holdFrame{Type: "refused", Refusal: "hold_inputs_unavailable", Reason: o.inputErr.Error()}
	}
	ctx, cancel := context.WithTimeout(ctx, min(o.remainingLocked(), 30*time.Second))
	defer cancel()
	// stopLocked has killed inspection groups. Wait for their leaders to exit
	// before reading mutable inputs, with the same bound as the digest scan.
	for _, child := range o.children {
		select {
		case <-child.done:
		case <-ctx.Done():
			return inputScanContextRefusal(ctx.Err())
		}
	}
	for _, input := range o.inputs {
		digest, err := holdArtifactDigest(ctx, input.path)
		if ctx.Err() != nil {
			return inputScanContextRefusal(ctx.Err())
		}
		if err != nil || digest != input.digest {
			return &holdFrame{Type: "refused", Refusal: "hold_input_changed", Reason: "input artifact " + input.name + " changed during the hold"}
		}
	}
	if refusal := inputScanContextRefusal(ctx.Err()); refusal != nil {
		return refusal
	}
	if o.remainingLocked() <= 0 {
		return inputScanContextRefusal(context.DeadlineExceeded)
	}
	return nil
}

// Hash binary contents and tree structure in lexical order without following
// symlinks. Artifact size is independent of the source patch's byte limits.
func holdArtifactDigest(ctx context.Context, root string) ([sha256.Size]byte, error) {
	h := sha256.New()
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		_, _ = fmt.Fprintf(h, "%q %d\n", relative, info.Mode())
		switch {
		case info.IsDir():
			return nil
		case info.Mode().IsRegular():
			_, _ = fmt.Fprintf(h, "%d\n", info.Size())
			return hashHoldInputFile(ctx, h, path, info)
		case info.Mode()&os.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err == nil {
				_, _ = fmt.Fprintf(h, "%q\n", target)
			}
			return err
		default:
			return fmt.Errorf("unsupported input artifact file type")
		}
	})
	var digest [sha256.Size]byte
	copy(digest[:], h.Sum(nil))
	return digest, err
}

func hashHoldInputFile(ctx context.Context, h io.Writer, path string, before fs.FileInfo) error {
	// Nonblocking open avoids hanging if an inspection replaces a file with a FIFO.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || !os.SameFile(before, info) {
		return fmt.Errorf("input artifact changed while reading")
	}
	n, err := io.Copy(h, holdInputReader{ctx: ctx, reader: f})
	if err != nil {
		return err
	}
	after, err := f.Stat()
	if err != nil {
		return err
	}
	if n != before.Size() || after.Size() != before.Size() || after.Mode() != before.Mode() || !after.ModTime().Equal(before.ModTime()) {
		return fmt.Errorf("input artifact changed while reading")
	}
	return nil
}

type holdInputReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r holdInputReader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(b)
}

func inputScanContextRefusal(err error) *holdFrame {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return &holdFrame{Type: "refused", Refusal: "hold_input_timeout", Reason: "input check timed out"}
	case errors.Is(err, context.Canceled):
		return &holdFrame{Type: "refused", Refusal: "hold_input_canceled", Reason: "input check canceled"}
	default:
		return nil
	}
}
