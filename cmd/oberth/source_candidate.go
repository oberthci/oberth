package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/runlog"
)

func (s *sourceSession) start(ctx context.Context, open func(context.Context, bool) (io.ReadCloser, error), final, native bool) error {
	s.native = native
	if s.offset > 0 {
		return s.reopen(ctx, open, final)
	}
	return s.open(ctx, open, final, native)
}

func (s *sourceSession) reopen(ctx context.Context, open func(context.Context, bool) (io.ReadCloser, error), final bool) error {
	s.closeInput()
	s.discardLiveFragment()
	end := s.offset + int64(len(s.buffer))
	expected := s.expectedPrefix
	if s.hashOffset >= s.offset {
		s.hashBuffer(end)
		expected = s.prefix.Sum(nil)
	}
	candidate := &sourceSession{offset: s.offset, skip: end, prefix: sha256.New(), expectedPrefix: expected, restartCount: s.restartCount}
	if err := candidate.open(ctx, open, final, s.native); err != nil {
		if publicerr.Classify(err).ID == "log_source_changed" {
			return s.rotated()
		}
		return err
	}
	if s.restartCount == nil {
		s.restartCount = candidate.restartCount
	}
	s.candidate = candidate
	return nil
}

func (s *sourceSession) discardLiveFragment() {
	if s.followInput {
		// A live transport can append an unterminated diagnostic before EOF.
		// Only committed bytes and complete buffered records prove its prefix.
		s.buffer = s.buffer[:bytes.LastIndexByte(s.buffer, '\n')+1]
	}
}

func (s *sourceSession) closeCandidate() {
	if s.candidate != nil {
		s.candidate.closeInput()
		s.candidate = nil
	}
}

func (s *sourceSession) fillPrefix(ctx context.Context) error {
	for range int(runlog.MaxScanBytes) / sourceBufferBytes {
		before := s.hashOffset
		err := s.fill(ctx)
		if s.skip == 0 || s.eof || err != nil || s.hashOffset == before {
			return err
		}
	}
	return nil
}

func (s *sourceSession) prefixMismatch(err error) bool {
	_, positional := s.source.(io.ReaderAt)
	short := s.skip > 0 && (s.eof || errors.Is(err, io.ErrUnexpectedEOF))
	return s.prefixChanged || short && (positional || !s.native)
}

func (s *sourceSession) fillCandidate(ctx context.Context) error {
	c := s.candidate
	err := c.fillPrefix(ctx)
	if c.prefixMismatch(err) {
		s.prefixChanged = true
		return io.ErrUnexpectedEOF
	}
	if c.life != nil && c.life.Err() != nil {
		err = c.lifeCause()
	}
	if c.skip > 0 {
		if c.eof || err != nil {
			s.closeCandidate()
			s.paceReopen(c.hashOffset, c.final)
		}
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return nil
		}
		return err
	}
	s.source, s.cancel, s.timeout, s.life, s.release = c.source, c.cancel, c.timeout, c.life, c.release
	s.pending, s.readOffset, s.eof, s.final, s.native = c.pending, c.readOffset, c.eof, c.final, c.native
	s.followInput = c.followInput
	s.prefix, s.hashOffset, s.expectedPrefix, s.prefixChanged = c.prefix, c.hashOffset, nil, false
	s.skip, s.restartCount = 0, c.restartCount
	if s.offset == c.offset {
		s.prefixRecordBytes, s.dropPartial = c.prefixRecordBytes, c.dropPartial
	}
	s.buffer = append(s.buffer, c.buffer...)
	s.paceReopen(c.hashOffset, c.final)
	s.candidate = nil
	return err
}
