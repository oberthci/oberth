package runlog

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"math"
	"os"
	"sync"

	"github.com/oberthci/oberth/internal/publicerr"
)

// CaptureRequest binds one source read to its gap and optional storage retry policy.
// Retry waits for the caller's backoff or returns its bounded context refusal.
type CaptureRequest struct {
	Source io.ReadCloser
	Gap    Gap
	Retry  func(context.Context) error
	// Complete refuses a partial source read instead of publishing it as archived.
	Complete bool
}

// Capture takes ownership of source, closing and joining its cancellation watcher.
// It consumes this reservation once. Spooling is bounded and outside the commit
// gate; cancellation keeps the durable interrupted receipt and never reopens it.
// Gap preserves source detail supplied by C5; generated reasons stay short.
// Capture changes no execution verdict.
func (r *Reservation) Capture(ctx context.Context, input CaptureRequest) error {
	source, gap := input.Source, input.Gap
	if source != nil {
		source = &onceSource{ReadCloser: source}
		defer func() { _ = source.Close() }()
	}
	if err := r.begin(source, gap); err != nil {
		return err
	}
	defer r.store.active.Delete(copyKey(r.run, r.entry))
	if err := ctx.Err(); err != nil {
		return storage(logOperationCanceledReason, err)
	}
	spool, err := r.stage(ctx, input.Retry)
	if err != nil {
		return err
	}
	defer r.store.closeSpool(spool)
	result := captureResult{detail: gap.Detail, unavailable: source == nil}
	if gap.Detail != "" || gap.Reason != "" {
		result.reason = incompleteReason
		if gap.Reason == PodMissing {
			result.reason = podMissingReason
		}
		if gap.Reason == NotRun {
			result.reason = notRunReason
		}
	}
	if source != nil {
		input.Source = source
		result, err = r.readCapture(ctx, spool, input, result)
		if err != nil {
			return err
		}
	}
	return retryCapture(ctx, input.Retry, func() error {
		return r.publishCapture(ctx, stagedCapture{spool: spool, result: result}, r.commit)
	})
}
func (r *Reservation) begin(source io.ReadCloser, gap Gap) error {
	if r == nil || r.store == nil || !r.used.CompareAndSwap(false, true) {
		return publicerr.New(publicerr.InvalidTransition, captureReservationAlreadyUsedReason, captureReservationRemedy, nil)
	}
	if (source == nil && gap.Detail == "" && gap.Reason == "") || (gap.Reason != "" && gap.Reason != PodMissing && gap.Reason != NotRun) {
		r.store.active.Delete(copyKey(r.run, r.entry))
		return publicerr.New(publicerr.InvalidInput, captureSourceOrDetailRequiredReason, captureSourceRemedy, nil)
	}
	return nil
}
func copySource(ctx context.Context, destination io.Writer, source io.ReadCloser, limit int64) (int64, error) {
	finished, joined := make(chan struct{}), make(chan struct{})
	var closeOnce sync.Once
	closeSource := func() { closeOnce.Do(func() { _ = source.Close() }) }
	go func() {
		defer close(joined)
		select {
		case <-ctx.Done():
			closeSource()
		case <-finished:
		}
	}()
	size, err := io.CopyBuffer(destination, io.LimitReader(source, limit), make([]byte, 32<<10))
	close(finished)
	closeSource()
	<-joined
	return size, err
}
func (r *Reservation) commit(ctx context.Context, input stagedCapture) error {
	s := r.store
	if err := s.lockWrite(ctx, r.run); err != nil {
		return err
	}
	defer s.unlock()
	saved, err := s.load(r.run)
	if err != nil {
		return err
	}
	at := position(saved, r.entry)
	if at < 0 {
		return storage(containerCaptureHasNoPendingReceiptReason, nil)
	}
	if saved.Containers[at].State == Captured {
		return s.save(r.run, saved)
	}
	if saved.Containers[at].State != Copying {
		return storage(containerCaptureHasNoPendingReceiptReason, nil)
	}
	return r.commitBytes(saved, input)
}
func (r *Reservation) commitBytes(saved index, input stagedCapture) error {
	s := r.store
	spool := input.spool
	at := position(saved, r.entry)
	file, err := s.openBody(r.run, os.O_CREATE|os.O_RDWR)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	if _, err := appendPosition(file, saved.Size); err != nil {
		return storage(cannotFindLogAppendPositionReason, err)
	}
	entry := saved.Containers[at]
	skip, result, err := r.captureOffset(file, &saved, &entry, input)
	if err != nil {
		return err
	}
	start := saved.Size
	keep := min(result.size-skip, max(0, s.limit-start))
	var digest string
	if !result.unavailable {
		digest, err = result.sourceDigest(skip + keep)
		if err != nil {
			return err
		}
	}
	if keep < result.size-skip {
		result.reason = limitReason
		result.explain(limitDetail)
	}
	if _, err = spool.Seek(skip, io.SeekStart); err != nil {
		return storage(cannotReadStagedContainerOutputReason, err)
	}
	written, err := io.CopyN(file, spool, keep)
	if err != nil {
		return storage(cannotCommitContainerBytesReason, err)
	}
	if err = file.Sync(); err != nil {
		return storage(cannotSyncContainerBytesReason, err)
	}
	saved.appendSource(at, span{start, start + written})
	entry.Start, entry.End = saved.Containers[at].Start, saved.Containers[at].End
	if !result.unavailable {
		entry.SourceBytes = skip + written
		entry.SourceSHA256 = digest
	}
	entry.State = Captured
	entry.Reason, entry.Detail = result.reason, result.detail
	saved.Containers[at] = entry
	saved.Size = start + written
	return r.finishCapture(file, saved, at, input)
}

func (r *Reservation) captureOffset(file *os.File, saved *index, entry *ContainerLog, input stagedCapture) (int64, captureResult, error) {
	result := input.result
	skip, rotated, err := retainedSourceOffset(*entry, result)
	if err != nil {
		return 0, result, err
	}
	if rotated {
		entry.SourceGeneration++
		result.reason = sourceRotatedReason
		result.explain(sourceRotatedDetail)
		if err := r.appendAssistText(file, saved, sourceRotatedDetail+"\n"); err != nil {
			return 0, result, err
		}
	}
	if (rotated || input.assist != nil) && result.reason != "" && saved.Reason == "" {
		saved.Reason, saved.Detail = result.reason, result.detail
	}
	return skip, result, nil
}

func retainedSourceOffset(entry ContainerLog, result captureResult) (int64, bool, error) {
	skip := entry.SourceBytes
	if result.unavailable || skip == 0 {
		return 0, false, nil
	}
	if result.size < skip {
		return 0, true, nil
	}
	digest, err := result.sourceDigest(skip)
	if err != nil {
		return 0, false, err
	}
	if digest != entry.SourceSHA256 {
		return 0, true, nil
	}
	return skip, false, nil
}

func (r *Reservation) finishCapture(file *os.File, saved index, at int, input stagedCapture) error {
	if input.assist != nil {
		return r.commitAssist(file, saved, at, *input.assist)
	}
	if saved.Containers[at].AssistSequence > 0 && r.entry.FinalExit != nil {
		if err := r.appendAssistText(file, &saved, assistExit(*r.entry.FinalExit)); err != nil {
			return err
		}
	}
	return r.store.save(r.run, saved)
}

type captureResult struct {
	digests        map[int64]string
	unavailable    bool
	size           int64
	reason, detail string
}

func (r *captureResult) explain(detail string) {
	if r.detail == "" {
		r.detail = detail
		return
	}
	r.detail += "\n" + detail
}

type onceSource struct {
	io.ReadCloser
	once sync.Once
	err  error
}

func (s *onceSource) Close() error { s.once.Do(func() { s.err = s.ReadCloser.Close() }); return s.err }

func (r *Reservation) stage(ctx context.Context, retry func(context.Context) error) (*os.File, error) {
	name := ".capture-" + rand.Text()
	var spool *os.File
	err := retryCapture(ctx, retry, func() error {
		var err error
		spool, err = r.store.root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
		return err
	})
	if err != nil {
		return nil, storage(cannotStageContainerOutputReason, err)
	}
	state := &spoolState{}
	r.store.spools.Store(spool, state)
	if err = retryCapture(ctx, retry, func() error { return r.store.root.Remove(name) }); err != nil {
		r.store.closeSpool(spool)
		return nil, storage(cannotUnlinkCaptureSpoolReason, err)
	}
	state.unlinked.Store(true)
	return spool, nil
}
func retryCapture(ctx context.Context, retry func(context.Context) error, operation func() error) error {
	for {
		if err := ctx.Err(); err != nil {
			return storage(logOperationCanceledReason, err)
		}
		err := operation()
		if err == nil || retry == nil {
			return err
		}
		if cause := retry(ctx); cause != nil {
			return errors.Join(err, cause)
		}
	}
}

type stagedCapture struct {
	spool  *os.File
	result captureResult
	assist *AssistCapture
}

func (r *Reservation) readCapture(ctx context.Context, spool *os.File, input CaptureRequest, result captureResult) (captureResult, error) {
	saved, err := r.store.load(r.run) // Published indexes are replaced atomically.
	if err != nil {
		return result, err
	}
	var cursor int64
	if at := position(saved, r.entry); at >= 0 {
		cursor = saved.Containers[at].SourceBytes
	}
	if err := r.store.archiveStep("capture.hash"); err != nil {
		return result, err
	}
	hashes := newSourceHashes(cursor)
	result.size, err = copySource(ctx, io.MultiWriter(spool, hashes), input.Source, min(r.store.limit, math.MaxInt64-1)+1)
	result.digests = hashes.digests
	if hashes.size == result.size {
		result.digests[result.size] = hashes.sum()
	}
	if ctx.Err() != nil {
		return result, storage(logOperationCanceledReason, ctx.Err())
	}
	if err != nil && input.Complete {
		return result, storage(interruptedReason, err)
	}
	if err != nil {
		result.reason = interruptedReason
		result.explain(interruptedDetail)
		result.explain(err.Error())
	}
	return result, nil
}

func (saved *index) appendSource(at int, part span) {
	entry := &saved.Containers[at]
	if entry.SourceBytes == 0 && entry.End == entry.Start {
		entry.Start, entry.End = part.start, part.end
	} else if part.end > part.start {
		saved.Segments = append(saved.Segments, segment{PodUID: entry.PodUID, Container: entry.Container, Start: part.start, End: part.end})
	}
}
