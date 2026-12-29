package service

import (
	"context"
	"encoding/json"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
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
	case model.EventReviewRecorded:
		e.Summary = "Review recorded for run " + e.RunID
		e.NextCommand = stepmodel.NextCall("run_get", map[string]any{"id": e.RunID})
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
	}
	data, _ := json.Marshal(model.HeldNotice{PatchOnly: h.PatchOnly, RepairRoute: h.HoldRepairRoute(), Step: s.watchStep(ctx, a, event, h.Step), NodeID: watchIdentifier(h.NodeID), PodUID: watchIdentifier(h.PodUID), Generation: h.Generation, HeldSince: h.HeldSince, OpenBy: h.OpenBy, SecondsAfterOpen: h.SecondsAfterOpen, HoldDeadline: h.HoldDeadline, Actionable: h.Actionable, Reason: h.FixedBlockReason()})
	return summary, data
}

func (s *Service) watchFinished(ctx context.Context, a actor.Actor, e *model.AgentEvent) stepmodel.RunStatus {
	if !validRunID(e.RunID) || !a.CanTouchRepository(e.Repo) {
		return ""
	}
	// The page already carries the canonical repository and full run identity.
	r, err := s.c.Runs.LookupRun(ctx, []string{e.Repo}, e.RunID)
	if err != nil || r.Repo != e.Repo || r.ID != e.RunID {
		return ""
	}
	if terminal(r.Status) {
		e.Summary = "Run " + e.RunID + " " + string(r.Status)
		if next := s.finishedEventAdvice(ctx, a, r); next != nil {
			e.NextCommand = next
		}
	}
	return r.Status
}

func (s *Service) finishedEventAdvice(ctx context.Context, a actor.Actor, r stateport.Run) *stepmodel.NextStep {
	var v stepmodel.RunSummary
	if r.Status == stepmodel.RunPassed {
		v = summary(stepmodel.RunSummary{Status: r.Status, DisplayReason: r.DisplayReason, Diagnostic: r.Diagnostic}, a.Admin, r.Origin.NativeUID())
		evidenceReason(&v, r.Origin)
	}
	if r.FinishedAt != nil && (r.Origin.AssistRequested || r.Origin.Assisted) && holdToolPolicy(a, r) == nil {
		head, err := s.c.HoldStore.AssistPatchHead(ctx, r.ID)
		if err != nil {
			return nil
		}
		v.AssistPatch = &stepmodel.AssistPatch{PatchDigest: head.Patch.Digest, State: head.Patch.State}
	}
	// Late-failure advice needs only the starts of the failed steps.
	r.Steps = nil
	permissions := s.nextAuthority(ctx, a, r, v)
	return runNext(r, v, holdSnapshot{}, permissions)
}
