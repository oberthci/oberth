package service

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/model"
)

// Keep the line bounded and use only fixed words and validated display IDs.
// Free-form release reasons, participant notes and step names stay out of it.
func (s *Service) watchHoldEnd(ctx context.Context, a actor.Actor, e model.AgentEvent) string {
	var end model.HoldEnd
	_ = json.Unmarshal(e.Data, &end)
	if r, err := s.resolveRun(ctx, a, runQuery{ID: e.RunID}); err == nil && r.Repo == e.Repo {
		end.Step = r.StepNames().StepSelector(end.Step)
	}
	outcome := "ended"
	switch end.Outcome {
	case "released", "resumed", "expired":
		outcome = end.Outcome
	}
	line := "Run " + e.RunID + " step " + watchIdentifier(end.Step) + " hold " + outcome
	if end.Outcome == "released" && end.Category != "" {
		line += "; category " + watchIdentifier(end.Category)
	}
	labels := []string{}
	for _, p := range end.Participants {
		if len(labels) == 8 {
			break
		}
		if (model.IssueSession{Agent: p.Label, Host: p.Host}).Valid() {
			labels = append(labels, p.Display())
		}
	}
	if len(labels) > 0 {
		line += "; " + strings.Join(labels, ", ")
	}
	return line
}

func watchIdentifier(id string) string {
	if id == "" || len(id) > 128 {
		return "unknown"
	}
	for _, c := range id {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("._-/:", c) {
			continue
		}
		return "unknown"
	}
	return id
}
