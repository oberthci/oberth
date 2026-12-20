package service

import (
	"context"
	"encoding/json"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func (s *Service) projectEvents(ctx context.Context, a actor.Actor, page *model.EventPage, own bool) {
	if !own {
		s.projectNativeEvents(ctx, a, page)
		return
	}
	// One page is one read: its finished runs share one advice budget.
	watch := withNextRead(ctx, "run_get")
	for i := range page.Events {
		if s.projectWatchEvent(watch, a, &page.Events[i], true) {
			continue
		}
		entry := model.EventPage{Events: page.Events[i : i+1]}
		s.projectNativeEvents(ctx, a, &entry)
	}
}

// Watch summaries use fixed words and bounded identifiers.
func (s *Service) projectWatchEvent(ctx context.Context, a actor.Actor, e *model.AgentEvent, journal bool) bool {
	var data json.RawMessage
	switch model.EventKind(e.Kind) {
	case model.EventRunHeld:
		e.Summary, data = s.watchHeldEvent(ctx, a, *e, journal)
		e.NextCommand = stepmodel.NextCall("run_hold_list", map[string]any{"id": e.RunID})
	case model.EventRunHoldEnded:
		e.Summary, data = s.watchHoldEnd(ctx, a, *e)
		e.NextCommand = stepmodel.NextCall("run_get", map[string]any{"id": e.RunID})
	case model.EventRunFinished:
		e.Summary = "Run " + e.RunID + " finished"
		e.NextCommand = stepmodel.NextCall("run_get", map[string]any{"id": e.RunID})
		status := s.watchFinished(ctx, a, e)
		data, _ = json.Marshal(map[string]string{"result": string(status)})
	case model.EventPromotionFinished:
		e.Summary = "Promotion " + e.PromotionID + " finished"
		e.NextCommand = stepmodel.NextCall("promote_status", map[string]any{"id": e.PromotionID})
		if p, err := s.visiblePromotion(ctx, a, e.PromotionID); err == nil && p.Repo == e.Repo {
			data, _ = json.Marshal(map[string]string{"result": string(p.Status)})
		}
	case model.EventPublicationFailed:
		e.Summary = "Publication for run " + e.RunID + " failed"
		e.NextCommand = stepmodel.NextCall("publication_list", map[string]any{"repo": e.Repo})
	case model.EventReleasePublished:
		e.Summary = "Release for run " + e.RunID + " published"
		e.NextCommand = stepmodel.NextCall("publication_list", map[string]any{"repo": e.Repo})
	default:
		return false
	}
	e.Data = data
	return true
}

func (s *Service) watchHeldEvent(ctx context.Context, a actor.Actor, event model.AgentEvent, journal bool) (string, json.RawMessage) {
	var h model.HeldNotice
	_ = json.Unmarshal(event.Data, &h)
	if journal && h.RunID == event.RunID && h.Generation > 0 {
		r, err := s.resolveRun(ctx, a, runQuery{ID: event.RunID, View: true})
		if err == nil && r.Repo == event.Repo {
			h = s.journalHoldAvailability(ctx, r, h)
		}
	}
	summary := "Run " + event.RunID + " held"
	if h.Blocked() {
		summary += "; not actionable"
		if reason := h.FixedBlockReason(); reason != "" {
			summary += ": " + reason
		}
	} else if !h.OpenBy.IsZero() {
		summary += "; open by " + h.OpenBy.UTC().Format(time.RFC3339)
	}
	data, _ := json.Marshal(model.HeldNotice{Step: s.watchStep(ctx, a, event, h.Step), NodeID: watchIdentifier(h.NodeID), HeldSince: h.HeldSince, OpenBy: h.OpenBy, SecondsAfterOpen: h.SecondsAfterOpen, HoldDeadline: h.HoldDeadline, Actionable: h.Actionable, Reason: h.FixedBlockReason()})
	return summary, data
}

func (s *Service) watchFinished(ctx context.Context, a actor.Actor, e *model.AgentEvent) stepmodel.RunStatus {
	r, err := s.resolveRun(ctx, a, runQuery{ID: e.RunID})
	if err != nil || r.Repo != e.Repo {
		return ""
	}
	switch r.Status {
	case stepmodel.RunFailed:
		e.Summary = "Run " + e.RunID + " failed"
	case stepmodel.RunCancelled:
		e.Summary = "Run " + e.RunID + " cancelled"
	case stepmodel.RunPassed:
		e.Summary = "Run " + e.RunID + " passed"
	}
	if v, err := s.view(ctx, a, r); err == nil {
		e.NextCommand = v.Next
	}
	return r.Status
}
