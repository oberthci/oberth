package service

import (
	"context"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stateport"
)

// walkLiveRuns bounds candidate history and shares live observations across list/count reads.
// A minute-stable SQL bound is inclusive; listedHolds applies the exact window.
func (s *Service) walkLiveRuns(ctx context.Context, f stateport.RunFilter, visit func(stateport.Run, holdSnapshot) (bool, error)) error {
	cutoff := s.c.Now().Add(-admissioncontract.MaxHoldTTL - time.Minute).Truncate(time.Minute)
	f.HoldFinishedSince = &cutoff
	f.Limit = stateport.RunPageLimit
	for {
		rows, err := s.c.Runs.Runs(ctx, f)
		if err != nil {
			return err
		}
		for _, r := range rows {
			stop, err := visit(r, s.listedHolds(ctx, r))
			if err != nil || stop {
				return err
			}
		}
		if len(rows) < f.Limit {
			return nil
		}
		f.Cursor = rows[len(rows)-1].ID
	}
}

// liveRunPage partitions active Running rows from Held with the same live predicate.
func (s *Service) liveRunPage(ctx context.Context, a actor.Actor, f stateport.RunFilter, held bool) (apicontract.RunPage, error) {
	page := apicontract.RunPage{Runs: []apicontract.RunRecord{}, ServerTime: s.c.Now()}
	if held && f.Active {
		return page, nil
	}
	want, newer := f.Limit, f.Newer
	var boundary int64
	if f.Cursor != "" {
		r, err := s.c.Runs.LookupRun(ctx, f.Repositories, f.Cursor)
		if err != nil {
			return page, err
		}
		boundary = r.Sequence
	}
	f.Cursor = ""
	f.Newer = false
	selected := []liveRunCandidate{}
	above := 0
	err := s.walkLiveRuns(ctx, f, func(r stateport.Run, live holdSnapshot) (bool, error) {
		if live.present() != held {
			return false, nil
		}
		page.Total++
		if livePagePrecedes(r.Sequence, boundary, newer) {
			above++
		}
		if livePageContains(r.Sequence, boundary, newer) {
			selected = keepLivePage(selected, liveRunCandidate{r, live}, want, newer)
		}
		return false, nil
	})
	if err != nil {
		return page, err
	}
	if newer {
		page.Offset = above - len(selected)
	} else {
		page.Offset = above
	}
	page.Runs, err = s.livePageRecords(ctx, a, selected)
	runPageCursors(&page)
	return page, err
}

type liveRunCandidate struct {
	run  stateport.Run
	live holdSnapshot
}

func (s *Service) livePageRecords(ctx context.Context, a actor.Actor, selected []liveRunCandidate) ([]apicontract.RunRecord, error) {
	records := []apicontract.RunRecord{}
	for _, c := range selected {
		r := c.run
		if !c.live.present() {
			r.Steps = nil
			r.NextStepOffset = nil
		}
		record, err := s.record(ctx, a, r, runRecordOptions{holds: &c.live})
		if err != nil {
			return nil, err
		}
		records = append(records, record)
	}
	return records, nil
}

func livePagePrecedes(sequence, boundary int64, newer bool) bool {
	return boundary > 0 && (sequence > boundary || !newer && sequence == boundary)
}
func livePageContains(sequence, boundary int64, newer bool) bool {
	return boundary == 0 || !newer && sequence < boundary || newer && sequence > boundary
}
func keepLivePage(selected []liveRunCandidate, candidate liveRunCandidate, want int, newer bool) []liveRunCandidate {
	if newer || len(selected) < want {
		selected = append(selected, candidate)
	}
	if len(selected) > want {
		selected = selected[1:]
	}
	return selected
}
