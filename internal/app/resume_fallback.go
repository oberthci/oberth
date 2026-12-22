package app

import (
	"context"
	"slices"
	"strings"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func resumeFallback(err error) string {
	reason := publicerr.Classify(err).Reason()
	if short, ok := strings.CutSuffix(reason, "; push for a full run"); ok && len(short+"; full run") <= 40 {
		return short + "; full run"
	}
	if reason == "run is still finishing" {
		return reason + "; full run"
	}
	return "resume unavailable; full run"
}

// A store refusal rolls back the whole batch. A concurrent heir or the
// workspace/secret check can therefore still fall back before native dispatch.
func (s *Submitter) acceptPush(ctx context.Context, r Receive, a acceptance) (acceptance, stateport.AcceptanceResult, error) {
	saved, err := s.d.Service.Accept(ctx, a.BatchAcceptance)
	code := publicerr.Classify(err).Code()
	if err == nil || (code != publicerr.InvalidTransition && code != publicerr.Conflict) || !slices.ContainsFunc(a.Runs, func(run stateport.Acceptance) bool { return run.Resume != nil }) {
		return a, saved, err
	}
	reason, detail := resumeFallback(err), publicerr.Classify(err).Detail
	r.Source = s.d.Source
	r.Updates = slices.Clone(r.Updates)
	for i := range r.Updates {
		r.Updates[i].Run = r.Updates[i].Run || r.Updates[i].Resume
		r.Updates[i].Resume = false
	}
	full, err := s.preparePush(ctx, r, true)
	if err != nil {
		return a, saved, err
	}
	for i := range full.Result.Outcomes {
		out := &full.Result.Outcomes[i]
		if out.RunID != "" {
			out.Reason, out.Detail = reason, detail
		}
	}
	for i := range full.Runs {
		full.Runs[i].Request.ResumeFallback, full.Runs[i].Request.ResumeFallbackDetail = reason, detail
	}
	saved, err = s.d.Service.Accept(ctx, full.BatchAcceptance)
	return full, saved, err
}
