package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/runlog"
)

func (s *sourceSession) prepare(ctx context.Context, read sourceRead, open func(context.Context, bool) (io.ReadCloser, error)) error {
	if s.closed {
		return sourceChanged(true)
	}
	s.timer.Reset(time.Minute)
	if s.reset {
		s.generation = max(s.generation, read.entry.SourceGeneration)
	}
	if read.entry.SourceGeneration > s.generation && (read.args.SourceGeneration == nil || *read.args.SourceGeneration == s.generation) {
		s.finishInput()
		if !s.eof || *read.args.SourceOffset < s.offset+int64(len(s.buffer)) {
			return nil
		}
		s.generation = read.entry.SourceGeneration
		s.reset = true
	}
	if read.args.SourceGeneration != nil && *read.args.SourceGeneration != s.generation {
		return sourceChanged(false)
	}
	if !s.reset {
		return nil
	}
	if *read.args.SourceOffset != 0 {
		return sourceChanged(false)
	}
	s.closeInput()
	s.emptyReopens = 0
	s.restartCount = nil
	s.buffer, s.offset, s.skip, s.eof, s.reset, s.lastOffset = nil, 0, 0, false, false, -1
	s.prefix, s.hashOffset, s.expectedPrefix, s.prefixChanged, s.dropPartial = sha256.New(), 0, nil, false, false
	s.archiveBytes, s.archiveState = read.entry.SourceBytes, read.entry.State
	return s.open(ctx, open, read.final(), read.native())
}

func (s *sourceSession) position(ctx context.Context, read sourceRead, open func(context.Context, bool) (io.ReadCloser, error)) error {
	offset := *read.args.SourceOffset
	if offset < s.offset || offset > s.offset+int64(len(s.buffer)) {
		return sourceChanged(false)
	}
	if s.hashOffset >= s.offset {
		s.hashBuffer(offset)
	}
	s.buffer, s.offset = s.buffer[offset-s.offset:], offset
	if read.entry.SourceGeneration > s.generation {
		return nil
	}
	return s.refreshInput(ctx, read, open)
}

func (s *sourceSession) refreshInput(ctx context.Context, read sourceRead, open func(context.Context, bool) (io.ReadCloser, error)) error {
	if !s.native || !read.native() {
		if s.archiveBytes != read.entry.SourceBytes || s.archiveState != read.entry.State {
			return s.archive(ctx, read, open)
		}
		s.final = read.final()
		return nil
	}
	if s.followingCandidate(read.args.SourceStopped) {
		return nil
	}
	if read.args.SourceStopped && !s.final && s.source != nil {
		return s.reopen(ctx, open, true)
	}
	if s.needsReopen(read.args.SourceStopped) {
		s.archiveBytes = read.entry.SourceBytes
		return s.recoverEOF(ctx, open, read.final())
	}
	return nil
}

func (s *sourceSession) followingCandidate(stopped bool) bool {
	if s.candidate == nil {
		return false
	}
	if stopped && !s.candidate.final {
		s.closeCandidate()
		return false
	}
	return true
}

func (s *sourceSession) needsReopen(stopped bool) bool {
	return stopped && !s.final || s.source == nil || s.liveEOF() && bytes.IndexByte(s.buffer, '\n') < 0
}

func (s *sourceSession) recoverEOF(ctx context.Context, open func(context.Context, bool) (io.ReadCloser, error), final bool) error {
	if s.emptyReopens >= sourceEOFReopens {
		return liveLogFailure(io.EOF)
	}
	if s.reopenTimer != nil {
		select {
		case <-s.reopenTimer.C:
		default:
			return nil
		}
	}
	s.emptyReopens++
	if err := s.reopen(ctx, open, final); err != nil {
		return err
	}
	s.reopenTimer = time.NewTimer(time.Second)
	return nil
}

func (s *sourceSession) page(ctx context.Context, read sourceRead, open func(context.Context, bool) (io.ReadCloser, error)) (apicontract.LogResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.prepare(ctx, read, open); err != nil {
		return apicontract.LogResult{}, err
	}
	offset := *read.args.SourceOffset
	if s.replay(offset) {
		return s.last, nil
	}
	if err := s.position(ctx, read, open); err != nil {
		return apicontract.LogResult{}, err
	}
	if err := s.readAvailable(ctx, read, open); err != nil {
		return apicontract.LogResult{}, err
	}
	out, err := s.window(ctx, read)
	s.lastOffset, s.last = offset, out
	if s.final && s.eof && !out.Meta.HasMore {
		s.closeInput()
	}
	return out, err
}

func (s *sourceSession) rotated() error {
	s.closeInput()
	s.generation++
	s.reset = true
	return sourceChanged(false)
}

func (s *sourceSession) window(ctx context.Context, read sourceRead) (apicontract.LogResult, error) {
	skipped := s.discardPartial()
	filter := logRequest(read.args).Filter
	filter.ByteOffset = new(s.offset)
	// The buffer starts at this cursor's known boundary, including a retained
	// fragment that was already printed before the native handoff.
	body, meta, err := runlog.ReadSource(ctx, io.NopCloser(bytes.NewReader(s.buffer)), filter, s.final && s.eof)
	if skipped > 0 {
		meta.WithheldBytes += skipped
		meta.WithheldLines++
		meta.Truncated = true
	}
	consumed := meta.SourceOffset - s.offset
	if meta.OmittedLongLines > 0 && consumed > 0 && s.buffer[consumed-1] != '\n' {
		s.dropPartial = true
	}
	return sourceResult(read, body, s.replyMeta(read, meta)), err
}

func (s *sourceSession) readAvailable(ctx context.Context, read sourceRead, open func(context.Context, bool) (io.ReadCloser, error)) error {
	fill := s.fill
	if s.candidate != nil {
		fill = s.fillCandidate
	}
	if s.source == nil && s.candidate == nil {
		return nil
	}
	if err := fill(ctx); err != nil {
		return s.readFailure(ctx, read, open, err)
	}
	if s.eof && s.skip > 0 {
		return s.rotated()
	}
	return nil
}

func (s *sourceSession) readFailure(ctx context.Context, read sourceRead, open func(context.Context, bool) (io.ReadCloser, error), err error) error {
	if s.life != nil && s.life.Err() != nil && !s.prefixChanged {
		return liveLogFailure(s.lifeCause())
	}
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		return liveLogFailure(err)
	}
	if read.entry.SourceGeneration > s.generation && !s.prefixChanged {
		s.closeInput()
		s.eof = true
		return nil
	}
	if _, positional := s.source.(io.ReaderAt); s.prefixChanged || positional || !s.native {
		return s.rotated()
	}
	s.closeStream()
	return s.recoverEOF(ctx, open, read.final())
}

func (s *sourceSession) resetResult(read sourceRead) apicontract.LogResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	return sourceResult(read, nil, runlog.Meta{SourceUID: s.uid, FollowGeneration: s.generation, Follow: true, HasMore: true})
}

func (s *sourceSession) archive(ctx context.Context, read sourceRead, open func(context.Context, bool) (io.ReadCloser, error)) error {
	s.closeInput()
	end := s.offset + int64(len(s.buffer))
	s.skip, s.eof = 0, false
	if err := s.open(ctx, open, read.final(), false); err != nil {
		return err
	}
	s.readOffset = end
	s.archiveBytes, s.archiveState = read.entry.SourceBytes, read.entry.State
	return nil
}

func (s *sourceSession) discardPartial() int64 {
	if !s.dropPartial {
		return 0
	}
	end := bytes.IndexByte(s.buffer, '\n')
	skipped := len(s.buffer)
	if end >= 0 {
		skipped = end + 1
		s.dropPartial = false
	}
	if s.hashOffset >= s.offset {
		s.hashBuffer(s.offset + int64(skipped))
	}
	s.buffer, s.offset = s.buffer[skipped:], s.offset+int64(skipped)
	return int64(skipped)
}

func (s *sourceSession) replay(offset int64) bool {
	return offset == s.lastOffset && (s.last.Meta.SourceOffset > offset || !s.last.Meta.Follow && !s.last.Meta.Copying)
}

func (s *sourceSession) replyMeta(read sourceRead, meta runlog.Meta) runlog.Meta {
	meta.SourceUID, meta.FollowGeneration = s.uid, s.generation
	meta.Follow, meta.Copying = read.native() && (!s.final || !s.eof), read.entry.State == runlog.Copying
	meta.HasMore = meta.HasMore || s.source != nil && (s.skip > 0 || s.final && !s.eof) || len(s.buffer) >= sourceBufferBytes || read.entry.SourceGeneration > s.generation
	meta.Truncated = meta.Truncated || meta.HasMore
	return meta
}

func (s *sourceSession) liveEOF() bool { return s.native && s.eof && !s.final }

func (s *sourceSession) lifeCause() error {
	return context.Cause(s.life)
}
