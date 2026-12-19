package service

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// Event history carries bounded summaries, never an opaque diagnostic fallback.
func (s *Service) projectNativeEvents(ctx context.Context, a actor.Actor, page *model.EventPage) {
	for i := range page.Events {
		e := &page.Events[i]
		switch model.EventKind(e.Kind) {
		case model.EventRunHoldEnded:
			var end model.HoldEnd
			if json.Unmarshal(e.Data, &end) != nil || end.RunID != e.RunID {
				e.Data = nil
				continue
			}
			r, err := s.resolveRun(ctx, a, runQuery{ID: e.RunID, View: true})
			if err != nil || r.Repo != e.Repo {
				e.Data = nil
				continue
			}
			s.projectHoldEnd(ctx, r, &end)
			e.Summary = "hold ended"
			if end.Outcome != "" {
				e.Summary = "hold " + end.Outcome
			}
			e.Data, _ = json.Marshal(end)
		case model.EventRunUpdated:
			e.Summary = nativeEventReason(e.Summary)
			if e.Summary == "" {
				e.Summary = "run updated"
			}
			e.Data = nil
		case model.EventRunFinished:
			e.Summary = nativeEventReason(e.Summary)
			if e.Summary == "" {
				e.Summary = "run finished"
			}
			e.Data = s.finishedEventData(ctx, a, *e)
		case model.EventRunHeld:
			e.Summary = reasonHeld
			e.Data = s.heldEventData(ctx, a, *e)
		}
	}
}

// Events have no typed resource provenance, so retain only the cause.
func nativeEventReason(reason string) string {
	if reason == "PriorityClass not found" {
		return reason
	}
	if name, ok := strings.CutPrefix(reason, `PriorityClass "`); ok {
		if name, ok = strings.CutSuffix(name, `" not found`); ok {
			if _, _, valid := stepmodel.MissingPriority(&stepmodel.NativeDiagnostic{Source: "node", Cause: "missing_priority_class", ResourceName: name}); valid {
				return "PriorityClass not found"
			}
		}
	}
	return safeNativeReason(reason)
}

func (s *Service) finishedEventData(ctx context.Context, a actor.Actor, e model.AgentEvent) json.RawMessage {
	var data struct {
		ResumedFrom string `json:"resumed_from"`
	}
	if json.Unmarshal(e.Data, &data) != nil || data.ResumedFrom == "" {
		return nil
	}
	r, err := s.resolveRun(ctx, a, runQuery{ID: data.ResumedFrom})
	if err != nil || r.Repo != e.Repo {
		return nil
	}
	data.ResumedFrom = r.ID
	body, _ := json.Marshal(data)
	return body
}

func (s *Service) heldEventData(ctx context.Context, a actor.Actor, e model.AgentEvent) json.RawMessage {
	var notice model.HeldNotice
	if json.Unmarshal(e.Data, &notice) != nil || notice.RunID != e.RunID {
		return nil
	}
	r, err := s.resolveRun(ctx, a, runQuery{ID: e.RunID})
	if err != nil || r.Repo != e.Repo || r.Origin.NativeUID() == "" {
		return nil
	}
	nodes, err := s.c.Runs.Nodes(ctx, r.ID)
	if err != nil {
		return nil
	}
	for _, node := range nodes {
		if node.NodeID == notice.NodeID && node.PodUID == notice.PodUID && node.PodUID != "" && node.Path == notice.Step {
			notice.Step = r.StepNames().StepSelector(notice.Step)
			body, _ := json.Marshal(notice)
			return body
		}
	}
	return nil
}
