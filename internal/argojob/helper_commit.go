package argojob

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"maps"
	"net"
	"os"
	"time"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/sourcedelivery"
	"k8s.io/utils/clock"
)

const commitStreamLimit = sourcedelivery.MaxMainArchiveBytes + maxHoldFrame + 4

type heldCommitArchive struct {
	request  holdRequest
	file     *os.File
	manifest assistpatch.Manifest
}

func sendCommitArchive(conn net.Conn, in io.Reader) error {
	if in == nil {
		return io.ErrUnexpectedEOF
	}
	copy := &io.LimitedReader{R: in, N: commitStreamLimit + 1}
	if _, err := io.Copy(conn, copy); err != nil {
		return err
	}
	if copy.N == 0 {
		return fmt.Errorf("fix checkout exceeds bound")
	}
	return conn.(*net.UnixConn).CloseWrite()
}

func (o *holdOwner) stageCommitRequest(ctx context.Context, r holdRequest, stream *holdStream) {
	o.mu.Lock()
	f := o.replyLocked(r)
	if f.Type != "" || o.stagingCommit || o.runtime.env("OBERTH_HOLD_SOURCE") != "1" {
		o.unlock()
		if f.Type == "" {
			f = commitSourceRefusal(r)
		}
		_ = stream.send(f)
		return
	}
	o.stagingCommit = true
	deadline := (clock.RealClock{}).Now().Add(min(o.remainingLocked(), 45*time.Second))
	o.unlock()

	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	_ = stream.conn.SetReadDeadline(deadline)
	staged, err := readCommitArchive(ctx, r, stream.conn, o.runtime.root)

	o.mu.Lock()
	o.stagingCommit = false
	f = o.replyLocked(r)
	if f.Type == "" {
		if err != nil || ctx.Err() != nil {
			f = commitSourceRefusal(r)
		} else {
			o.dropCommitArchive()
			o.stagedCommit = staged
			staged = nil
			f = holdFrame{Type: "exit", Generation: r.Generation, OperationID: r.OperationID}
		}
	}
	o.unlock()
	if staged != nil {
		_ = staged.file.Close()
	}
	_ = stream.send(f)
}

func readCommitArchive(ctx context.Context, r holdRequest, in io.Reader, scratch string) (*heldCommitArchive, error) {
	var header commitArchiveHeader
	if err := readHoldFrame(in, &header); err != nil || header.Bytes <= 0 || header.Bytes > sourcedelivery.MaxMainArchiveBytes {
		return nil, assistpatch.Unavailable(err)
	}
	manifest, err := assistpatch.DecodeManifest(header.Manifest)
	if err != nil || manifest.PodUID != r.UID || len(manifest.Commit) != len(r.FixSHA) {
		return nil, assistpatch.Unavailable(err)
	}
	f, err := os.CreateTemp(scratch, ".live-checkout-")
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			_ = f.Close()
		}
	}()
	// The owner alone keeps the archive descriptor. Inspection cannot name
	// staged content or turn the staged filename into a source locator.
	if err = os.Remove(f.Name()); err != nil {
		return nil, err
	}
	hash := sha256.New()
	_, err = io.CopyN(io.MultiWriter(f, hash), &commitArchiveReader{ctx: ctx, Reader: in}, header.Bytes)
	if err != nil || fmt.Sprintf("%x", hash.Sum(nil)) != header.Digest {
		return nil, assistpatch.Unavailable(err)
	}
	keep = true
	return &heldCommitArchive{request: r, file: f, manifest: manifest}, nil
}

func commitSourceRefusal(r holdRequest) holdFrame {
	return holdFrame{Type: "refused", Generation: r.Generation, OperationID: r.OperationID, Refusal: "hold_commit_source", Reason: "fix checkout unavailable"}
}

func (o *holdOwner) dropCommitArchive() {
	if o.stagedCommit != nil {
		_ = o.stagedCommit.file.Close()
		o.stagedCommit = nil
	}
}

func (o *holdOwner) activateHeldCommit(ctx context.Context, r holdRequest) *holdFrame {
	staged := o.stagedCommit
	if staged != nil && staged.request.Generation == r.Generation && staged.request.OperationID == r.OperationID && staged.request.FixSHA == r.FixSHA {
		if err := o.settleInspections(ctx); err != nil {
			return new(commitSourceRefusal(r))
		}
		if err := o.installHeldCommit(ctx, staged); err == nil {
			o.resetCapture()
			// Keep the manifest digest: later captures carry the one that the
			// server recorded when it delivered this Pod's source.
			o.manifest, o.manifestErr = staged.manifest, nil
			o.delivered = maps.Clone(staged.manifest.Files)
			if ctx.Err() == nil && o.remainingLocked() > 0 {
				return nil
			}
			o.closeLocked()
			return &holdFrame{Type: "closed", Reason: "hold expired"}
		}
	}
	frame := commitSourceRefusal(r)
	return &frame
}

// An inspection that this rerun stopped restores its Git checkpoint when it
// ends. Restore it before the switch, or it replaces the installed checkout.
func (o *holdOwner) settleInspections(ctx context.Context) error {
	for _, child := range o.children {
		if child.git == nil {
			continue
		}
		_, err := child.git.Restore(ctx, o.sourceRoot())
		child.git.Close()
		child.git = nil
		if err != nil {
			o.gitRestoreFailed, o.captureErr = true, err
			return err
		}
	}
	return nil
}
