package main

import (
	"context"
	"io"
	"time"
)

const sourceMaxIdleReopenPause = 5 * time.Minute
const sourceMaxReplayReopenPause = time.Minute
const sourceFinalReopens = 10

func (s *sourceSession) recoverEOF(ctx context.Context, open func(context.Context, bool) (io.ReadCloser, error), final bool) error {
	if final && s.finalReopens >= sourceFinalReopens {
		return liveLogFailure(io.EOF)
	}
	if s.reopenTimer != nil && (!final || s.finalReopens > 0) {
		select {
		case <-s.reopenTimer.C:
		default:
			if end := s.offset + int64(len(s.buffer)); end > s.reopenOffset {
				s.paceReopen(end, final)
			}
			return nil
		}
	}
	if err := s.reopen(ctx, open, final); err != nil {
		return err
	}
	if final {
		s.finalReopens++
		s.reopenTimer = time.NewTimer(time.Second)
	}
	return nil
}

func (s *sourceSession) paceReopen(replayed int64, final bool) {
	if final {
		return
	}
	end := s.offset + int64(len(s.buffer))
	added := max(int64(0), end-s.reopenOffset)
	// One tiny append cannot buy another full historical replay each second.
	seconds := max(int64(1), (replayed-1)/max(int64(sourceReadBytes), added)+1)
	pause := time.Duration(min(int64(sourceMaxReplayReopenPause/time.Second), seconds)) * time.Second
	if added == 0 {
		idle := min(sourceMaxIdleReopenPause, max(time.Second, min(sourceMaxIdleReopenPause, s.reopenDelay)*2))
		pause = max(pause, idle)
	}
	s.reopenDelay, s.reopenOffset = pause, end
	if s.reopenTimer != nil {
		s.reopenTimer.Stop()
	}
	s.reopenTimer = time.NewTimer(s.reopenDelay)
}
