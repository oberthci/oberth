package app

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestCreateFeedbackRetainsCallerAndBoundedAction(t *testing.T) {
	for _, name := range []string{"branch", "manual", "release", "rerun", "schedule", "long-selector"} {
		t.Run(name, func(t *testing.T) {
			r := stateport.Run{}
			r.ID, r.Origin.Trigger = "run-id", model.TriggerBranch
			switch name {
			case "manual":
				r.Origin.RequestedFile = ".oberth/walk.yaml"
			case "release":
				r.Release, r.Origin.Trigger = true, model.TriggerTag
			case "rerun":
				r.Origin.RerunOf = "previous"
			case "schedule":
				r.Origin.Trigger = model.TriggerSchedule
			case "long-selector":
				r.Origin.RequestedFile = strings.Repeat("a", 100) + ".yaml"
			}
			e := createFeedback(r, refusal("create", publicerr.New(publicerr.InvalidInput, "Workflow quota exceeded", "Native action.", nil)))
			if publicerr.CheckMessage(e.Reason(), 40) != nil || publicerr.CheckMessage(e.Remedy(), 120) != nil {
				t.Fatal(e)
			}
			if name == "branch" || name == "manual" {
				if !strings.Contains(e.Remedy(), "-o oberth.run=1") {
					t.Fatal(e)
				}
				if name == "manual" && !strings.Contains(e.Remedy(), "oberth.file=.oberth/walk.yaml") {
					t.Fatal(e)
				}
			} else if !strings.Contains(e.Remedy(), "oberth run rerun run-id") || strings.Contains(e.Remedy(), "Push") {
				t.Fatal(e)
			}
			if name == "release" && !strings.Contains(e.Remedy(), "administrator") {
				t.Fatal(e)
			}
		})
	}
}
