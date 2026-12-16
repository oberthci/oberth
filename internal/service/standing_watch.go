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
	for i := range page.Events {
		if s.projectWatchEvent(ctx, a, &page.Events[i]) {
			continue
		}
		entry := model.EventPage{Events: page.Events[i : i+1]}
		s.projectNativeEvents(ctx, a, &entry)
	}
}

// Watch summaries use fixed words and bounded identifiers.
func (s *Service) projectWatchEvent(ctx context.Context, a actor.Actor, e *model.AgentEvent) bool {
	var data json.RawMessage
	switch model.EventKind(e.Kind) {
	case model.EventRunHeld:
		var h model.HeldNotice
		_ = json.Unmarshal(e.Data, &h)
		e.Summary = "Run " + e.RunID + " held"
		if h.Blocked() {
			e.Summary += "; not actionable"
			if reason := h.FixedBlockReason(); reason != "" {
				e.Summary += ": " + reason
			}
		} else if !h.OpenBy.IsZero() {
			e.Summary += "; open by " + h.OpenBy.UTC().Format(time.RFC3339)
		}
		e.NextCommand = watchCommand("run_hold_list", map[string]string{"id": e.RunID})
		data, _ = json.Marshal(model.HeldNotice{NodeID: watchIdentifier(h.NodeID), HeldSince: h.HeldSince, OpenBy: h.OpenBy, SecondsAfterOpen: h.SecondsAfterOpen, HoldDeadline: h.HoldDeadline, Actionable: h.Actionable, Reason: h.FixedBlockReason()})
	case model.EventRunHoldEnded:
		e.Summary = s.watchHoldEnd(ctx, a, *e)
		e.NextCommand = watchCommand("run_get", map[string]string{"id": e.RunID})
	case model.EventRunFinished:
		e.Summary = "Run " + e.RunID + " finished"
		e.NextCommand = watchCommand("run_get", map[string]string{"id": e.RunID})
		status := s.watchFinished(ctx, a, e)
		data, _ = json.Marshal(map[string]string{"result": string(status)})
	case model.EventPromotionFinished:
		e.Summary = "Promotion " + e.PromotionID + " finished"
		e.NextCommand = watchCommand("promote_status", map[string]string{"id": e.PromotionID})
		if p, err := s.visiblePromotion(ctx, a, e.PromotionID); err == nil && p.Repo == e.Repo {
			data, _ = json.Marshal(map[string]string{"result": string(p.Status)})
		}
	case model.EventPublicationFailed:
		e.Summary = "Publication for run " + e.RunID + " failed"
		e.NextCommand = watchCommand("publication_list", map[string]string{"repo": e.Repo})
	case model.EventReleasePublished:
		e.Summary = "Release for run " + e.RunID + " published"
		e.NextCommand = watchCommand("publication_list", map[string]string{"repo": e.Repo})
	default:
		return false
	}
	e.Data = data
	return true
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
		if r.Origin.HasAssistance() {
			e.NextCommand = "commit the patch and push without assist"
		} else if r.Origin.Trigger == model.TriggerBranch && r.CommitSHA != nil {
			e.NextCommand = watchCommand("promote", map[string]string{"repo": r.Repo, "sha": *r.CommitSHA})
		}
	}
	return r.Status
}

func watchCommand(name string, args map[string]string) string {
	body, _ := json.Marshal(args)
	return name + " " + string(body)
}
