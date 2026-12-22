package app

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestCreateFeedbackRetainsCallerAndBoundedAction(t *testing.T) {
	for _, tc := range []struct {
		name        string
		trigger     model.RunTrigger
		file, rerun string
		release     bool
		want        string
	}{
		{name: "branch", trigger: model.TriggerBranch, want: "-o oberth.run=1"},
		{name: "manual", trigger: model.TriggerBranch, file: ".oberth/walk.yaml", want: "oberth.file=.oberth/walk.yaml"},
		{name: "release", trigger: model.TriggerTag, release: true, want: "Ask an administrator to rerun with oberth run rerun run-id."},
		{name: "rerun", trigger: model.TriggerBranch, rerun: "previous", want: "Rerun with oberth run rerun run-id."},
		{name: "schedule", trigger: model.TriggerSchedule, want: "Rerun with oberth run rerun run-id."},
		{name: "long-selector", trigger: model.TriggerBranch, file: strings.Repeat("a", 100) + ".yaml", want: "Rerun with oberth run rerun run-id."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := stateport.Run{Release: tc.release}
			r.ID, r.Origin.Trigger = "run-id", tc.trigger
			r.Origin.RequestedFile, r.Origin.RerunOf = tc.file, tc.rerun
			e := createFeedback(r, refusal("create", publicerr.New(publicerr.InvalidInput, "Workflow quota exceeded", "Native action.", nil)))
			if publicerr.CheckMessage(e.Reason(), 40) != nil || publicerr.CheckMessage(e.Remedy(), 120) != nil || !strings.Contains(e.Remedy(), tc.want) {
				t.Fatal(e)
			}
		})
	}
}
