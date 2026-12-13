package service

import (
	"context"
	"slices"

	"github.com/oberthci/oberth/internal/stateport"
)

// Deliver only the stops committed by this receipt, outside its receive.
func (s *Service) stopDeleted(stops []stateport.Obligation) {
	if len(stops) == 0 {
		return
	}
	s.mu.Lock()
	if s.closing {
		s.mu.Unlock()
		return
	}
	stops = slices.Clone(stops)
	s.tasks.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.tasks.Done()
		for _, stop := range stops {
			if err := s.deliverDeletedStop(s.ctx, stop); err != nil && s.ctx.Err() == nil {
				s.c.OnError(err)
			}
		}
	}()
}

func (s *Service) deliverDeletedStop(ctx context.Context, stop stateport.Obligation) error {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	r, err := s.c.Runs.Run(ctx, stop.RunID)
	if err != nil {
		return err
	}
	return s.c.Exec.Cancel(ctx, r, stop.Value == stateport.ObligationTerminate)
}
