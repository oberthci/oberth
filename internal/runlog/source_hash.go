package runlog

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"os"
)

// sourceHashes records the old cursor and full source in the spool's write pass.
type sourceHashes struct {
	hash         hash.Hash
	cursor, size int64
	digests      map[int64]string
}

func newSourceHashes(cursor int64) *sourceHashes {
	h := &sourceHashes{hash: sha256.New(), cursor: cursor, digests: map[int64]string{}}
	h.digests[0] = h.sum()
	return h
}

func (h *sourceHashes) sum() string { return hex.EncodeToString(h.hash.Sum(nil)) }

func (h *sourceHashes) Write(p []byte) (int, error) {
	n := len(p)
	if h.cursor > h.size && h.cursor <= h.size+int64(n) {
		at := h.cursor - h.size
		_, _ = h.hash.Write(p[:at])
		h.digests[h.cursor] = h.sum()
		p = p[at:]
	}
	_, _ = h.hash.Write(p)
	h.size += int64(n)
	return n, nil
}

type sourceDigestNeeded struct{ size int64 }

func (*sourceDigestNeeded) Error() string { return cannotReadStagedContainerOutputReason }

func (r captureResult) sourceDigest(size int64) (string, error) {
	if digest, ok := r.digests[size]; ok {
		return digest, nil
	}
	return "", &sourceDigestNeeded{size: size}
}

// A concurrent append can shorten the retained prefix after spooling. Prepare
// that digest outside the gate, then recheck the current receipt at commit.
func (r *Reservation) publishCapture(ctx context.Context, input stagedCapture, commit func(context.Context, stagedCapture) error) error {
	if input.result.digests == nil {
		input.result.digests = newSourceHashes(0).digests
	}
	for {
		if err := ctx.Err(); err != nil {
			return storage(logOperationCanceledReason, err)
		}
		err := commit(ctx, input)
		var needed *sourceDigestNeeded
		if !errors.As(err, &needed) {
			return err
		}
		digest, err := r.store.digestSource(input.spool, needed.size)
		if err != nil {
			return storage(cannotReadStagedContainerOutputReason, err)
		}
		input.result.digests[needed.size] = digest
	}
}

func (s *Store) digestSource(spool *os.File, size int64) (string, error) {
	if err := s.archiveStep("capture.hash"); err != nil {
		return "", err
	}
	h := sha256.New()
	if _, err := io.Copy(h, io.NewSectionReader(spool, 0, size)); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
