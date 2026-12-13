package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"sync"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
)

const sourceReadBytes = 32 << 10
const sourceReadTimeout = 5 * time.Second
const sourceBufferBytes = int(runlog.MaxScanBytes / 8)
const sourceCursorsPerIdentity = 8
const sourceEOFReopens = 10

type sourceSessions struct {
	mu      sync.Mutex
	entries map[string]*sourceSession
	closed  bool
}

type sourceRead struct {
	run   stateport.Run
	entry runlog.ContainerLog
	args  apicontract.RunLogsArgs
}

type sourceChunk struct {
	body []byte
	err  error
}

type sourceSession struct {
	mu                             sync.Mutex
	identity                       string
	run, node, pod, container, uid string
	generation                     int64
	candidate                      *sourceSession
	restartCount                   *int32
	source                         io.ReadCloser
	cancel                         context.CancelFunc
	timeout                        context.CancelFunc
	life                           context.Context
	release                        func()
	pending                        chan sourceChunk
	readOffset                     int64
	prefix                         hash.Hash
	hashOffset                     int64
	expectedPrefix                 []byte
	prefixChanged                  bool
	prefixRecordBytes              int64
	buffer                         []byte
	offset, skip                   int64
	eof, reset, final, closed      bool
	native                         bool
	archiveBytes                   int64
	archiveState                   runlog.CaptureState
	dropPartial                    bool
	timer                          *time.Timer
	reopenTimer                    *time.Timer
	emptyReopens                   int
	lastOffset                     int64
	last                           apicontract.LogResult
}

func sourceChanged(identity bool) *publicerr.Error {
	p := publicerr.New(publicerr.Conflict, "Log source changed.", "Read the run log again with a fresh source cursor.", nil)
	p.ID = "log_source_changed"
	if identity {
		p.ID = "log_source_identity"
	}
	return p
}

func (c *sourceSessions) session(ctx context.Context, read sourceRead, open func(context.Context, bool) (io.ReadCloser, error)) (*sourceSession, error) {
	c.mu.Lock()
	s, err := c.lookup(read)
	c.mu.Unlock()
	if err != nil || read.args.SourceUID != "" {
		return s, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, liveLogFailure(context.Canceled)
	}
	if err := s.start(ctx, open, read.final(), read.native()); err != nil {
		c.mu.Lock()
		delete(c.entries, s.uid)
		c.mu.Unlock()
		return nil, err
	}
	s.timer = time.AfterFunc(time.Minute, func() { c.remove(s.uid) })
	return s, nil
}

func (s *sourceSession) start(ctx context.Context, open func(context.Context, bool) (io.ReadCloser, error), final, native bool) error {
	s.native = native
	if s.offset > 0 {
		return s.reopen(ctx, open, final)
	}
	return s.open(ctx, open, final, native)
}

// lookup reserves an entry while holding only the cursor map's mutex. Native
// opening never blocks reads or cleanup of another source.
func (c *sourceSessions) lookup(read sourceRead) (*sourceSession, error) {
	if c.closed {
		return nil, liveLogFailure(context.Canceled)
	}
	if read.args.SourceUID != "" {
		s := c.entries[read.args.SourceUID]
		if s == nil {
			p := publicerr.New(publicerr.Conflict, "Log source cursor expired.", "Clear source_uid and read again with the same source_offset and source_generation.", nil)
			p.ID = "log_source_expired"
			return nil, p
		}
		if !s.owns(read) {
			return nil, sourceChanged(true)
		}
		return s, nil
	}
	if err := c.checkCapacity(read.args.ReaderIdentity); err != nil {
		return nil, err
	}
	token := make([]byte, 16)
	if _, err := rand.Read(token); err != nil {
		return nil, liveLogFailure(err)
	}
	s := &sourceSession{identity: read.args.ReaderIdentity, run: read.run.ID, node: read.entry.NodeID, pod: read.entry.PodUID, container: read.entry.Container, generation: read.entry.SourceGeneration, offset: *read.args.SourceOffset, skip: *read.args.SourceOffset, lastOffset: -1, prefix: sha256.New()}
	if s.offset > 0 && s.offset == read.entry.SourceBytes && read.entry.SourceSHA256 != "" {
		expected, err := hex.DecodeString(read.entry.SourceSHA256)
		if err != nil {
			return nil, liveLogFailure(err)
		}
		s.expectedPrefix = expected
	}
	s.uid = read.entry.PodUID + "~" + hex.EncodeToString(token)
	s.archiveBytes, s.archiveState = read.entry.SourceBytes, read.entry.State
	if c.entries == nil {
		c.entries = make(map[string]*sourceSession)
	}
	c.entries[s.uid] = s
	return s, nil
}

func (c *sourceSessions) checkCapacity(identity string) error {
	if len(c.entries) >= 64 {
		return publicerr.New(publicerr.Unavailable, "Log source cursor limit reached.", "Close unused source cursors and retry the log.", nil)
	}
	owned := 0
	for _, s := range c.entries {
		if s.identity == identity {
			owned++
		}
	}
	if owned >= sourceCursorsPerIdentity {
		return publicerr.New(publicerr.Unavailable, "Identity source cursor limit reached.", "Close unused source cursors and retry the log.", nil)
	}
	return nil
}

func (c *sourceSessions) closeOwned(id string, q apicontract.RunLogsArgs) error {
	c.mu.Lock()
	s := c.entries[q.SourceUID]
	if s != nil && (s.run != id || s.node != q.NodeID || s.container != q.Container) {
		c.mu.Unlock()
		return sourceChanged(true)
	}
	delete(c.entries, q.SourceUID)
	c.mu.Unlock()
	if s != nil {
		s.close()
	}
	return nil
}

func (s *sourceSession) open(ctx context.Context, open func(context.Context, bool) (io.ReadCloser, error), final, native bool) error {
	release := func() {}
	if native {
		var err error
		release, err = apicontract.ReserveNativeLog(ctx)
		if err != nil {
			return err
		}
	}
	life, cancel := context.WithCancelCause(context.WithoutCancel(ctx))
	stop := context.AfterFunc(ctx, func() { cancel(context.Cause(ctx)) })
	source, err := open(life, !final)
	stop()
	if ctx.Err() != nil && err == nil {
		_ = source.Close()
		err = ctx.Err()
	}
	if err != nil {
		cancel(err)
		release()
		return liveLogFailure(err)
	}
	if identity, ok := source.(interface{ LogRestartCount() int32 }); ok {
		count := identity.LogRestartCount()
		if s.restartCount != nil && *s.restartCount != count {
			cancel(context.Canceled)
			_ = source.Close()
			release()
			return sourceChanged(false)
		}
		s.restartCount = &count
	}
	if _, retained := source.(retainedSource); retained {
		native = false
		release()
		release = func() {}
	}
	closeSource := sync.OnceFunc(func() { _ = source.Close() })
	stopClose := context.AfterFunc(life, closeSource)
	s.source, s.release, s.final, s.native, s.life = source, release, final, native, life
	s.cancel = func() { stopClose(); cancel(context.Canceled); closeSource() }
	s.timeout = func() { cancel(context.DeadlineExceeded) }
	s.readOffset = 0
	return nil
}

func (c *sourceSessions) remove(uid string) {
	c.mu.Lock()
	s := c.entries[uid]
	delete(c.entries, uid)
	c.mu.Unlock()
	if s != nil {
		s.close()
	}
}

func (c *sourceSessions) closeRun(id string) {
	c.mu.Lock()
	var closing []*sourceSession
	for uid, s := range c.entries {
		if id == "" || s.run == id {
			closing = append(closing, s)
			delete(c.entries, uid)
		}
	}
	if id == "" {
		c.closed = true
	}
	c.mu.Unlock()
	for _, s := range closing {
		s.close()
	}
}

func (s *sourceSession) finishInput() {
	s.closeCandidate()
	if s.source == nil {
		s.eof = true
	}
	if !s.final && s.pending != nil {
		pending, timeout := s.pending, s.timeout
		joined := make(chan sourceChunk, 1)
		s.pending = joined
		timer := time.AfterFunc(sourceReadTimeout, timeout)
		go func() {
			chunk := <-pending
			timer.Stop()
			joined <- chunk
		}()
	}
	s.final = true
}

func (s *sourceSession) closeInput() {
	s.closeCandidate()
	if s.reopenTimer != nil {
		s.reopenTimer.Stop()
		s.reopenTimer = nil
	}
	s.closeStream()
}

func (s *sourceSession) closeStream() {
	if s.source == nil {
		return
	}
	s.cancel()
	if s.pending != nil {
		chunk := <-s.pending
		s.appendChunk(chunk)
		s.pending = nil
	}
	s.release()
	s.source, s.cancel, s.release, s.life, s.timeout = nil, nil, nil, nil, nil
}

func (s *sourceSession) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	if s.timer != nil {
		s.timer.Stop()
	}
	s.closeInput()
	s.buffer = nil
}

func (s *sourceSession) next() {
	if s.pending != nil || s.eof {
		return
	}
	pending := make(chan sourceChunk, 1)
	source := s.source
	s.pending = pending
	var timeout func()
	if s.final && s.native {
		timeout = s.timeout
	}
	if at, ok := source.(io.ReaderAt); ok {
		pending <- readSourceChunk(func(p []byte) (int, error) {
			n, err := at.ReadAt(p, s.readOffset)
			s.readOffset += int64(n)
			return n, err
		}, timeout)
		return
	}
	go func() { pending <- readSourceChunk(source.Read, timeout) }()
}

func (s *sourceSession) fill(ctx context.Context) error {
	timer := time.NewTimer(100 * time.Millisecond)
	defer timer.Stop()
	read := 0
	for len(s.buffer) < sourceBufferBytes && read < sourceBufferBytes && !s.eof {
		s.next()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return nil
		case chunk := <-s.pending:
			s.pending = nil
			read += len(chunk.body)
			s.appendChunk(chunk)
			if s.prefixChanged {
				return io.ErrUnexpectedEOF
			}
			switch {
			case errors.Is(chunk.err, io.ErrNoProgress):
				s.eof = s.final
				return nil
			case errors.Is(chunk.err, io.EOF):
				s.eof = true
			case chunk.err != nil:
				return chunk.err
			case len(chunk.body) == 0:
				return nil
			}
		}
	}
	return nil
}

func (s *sourceSession) appendChunk(chunk sourceChunk) {
	skip := min(s.skip, int64(len(chunk.body)))
	s.skip -= skip
	if skip > 0 {
		// Rebuild the record at the cursor, excluding any buffered bytes that
		// an input reopen also skips past.
		record := chunk.body[:min(skip, max(0, s.offset-s.hashOffset))]
		if end := bytes.LastIndexByte(record, '\n'); end >= 0 {
			s.prefixRecordBytes = 0
			record = record[end+1:]
		}
		s.prefixRecordBytes += int64(len(record))
		if s.hashOffset+skip >= s.offset {
			s.dropPartial = s.prefixRecordBytes > runlog.MaxRecordBytes
		}
		_, _ = s.prefix.Write(chunk.body[:skip])
		s.hashOffset += skip
	}
	if s.skip == 0 && s.expectedPrefix != nil {
		s.prefixChanged = !bytes.Equal(s.prefix.Sum(nil), s.expectedPrefix)
		s.expectedPrefix = nil
	}
	if int64(len(chunk.body)) > skip {
		s.emptyReopens = 0
	}
	s.buffer = append(s.buffer, chunk.body[skip:]...)
}

func (s *sourceSession) hashBuffer(end int64) {
	if end > s.hashOffset {
		_, _ = s.prefix.Write(s.buffer[s.hashOffset-s.offset : end-s.offset])
		s.hashOffset = end
	}
}

func (s *sourceSession) reopen(ctx context.Context, open func(context.Context, bool) (io.ReadCloser, error), final bool) error {
	s.closeInput()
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
		}
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return nil
		}
		return err
	}
	s.source, s.cancel, s.timeout, s.life, s.release = c.source, c.cancel, c.timeout, c.life, c.release
	s.pending, s.readOffset, s.eof, s.final, s.native = c.pending, c.readOffset, c.eof, c.final, c.native
	s.prefix, s.hashOffset, s.expectedPrefix, s.prefixChanged = c.prefix, c.hashOffset, nil, false
	s.skip, s.restartCount = 0, c.restartCount
	if s.offset == c.offset {
		s.prefixRecordBytes, s.dropPartial = c.prefixRecordBytes, c.dropPartial
	}
	s.buffer = append(s.buffer, c.buffer...)
	if len(c.buffer) > 0 {
		s.emptyReopens = 0
	}
	s.candidate = nil
	return err
}

func (s *sourceSession) owns(read sourceRead) bool {
	return s.identity == read.args.ReaderIdentity && s.run == read.run.ID && s.node == read.entry.NodeID && s.pod == read.entry.PodUID && s.container == read.entry.Container
}

func (read sourceRead) native() bool { return read.entry.State == runlog.Following }
func (read sourceRead) final() bool {
	return read.entry.State == runlog.Captured || read.native() && read.args.SourceStopped
}

func readSourceChunk(read func([]byte) (int, error), timeout func()) sourceChunk {
	if timeout != nil {
		timer := time.AfterFunc(sourceReadTimeout, timeout)
		defer timer.Stop()
	}
	body := make([]byte, sourceReadBytes)
	n, err := read(body)
	return sourceChunk{body[:n], err}
}
