package stateport

import (
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestHoldSupersessionRequiresNewPush(t *testing.T) {
	old := Run{RunSummary: stepmodel.RunSummary{ID: "old", Repo: "origin/team/repo", Ref: "refs/heads/topic", ObjectSHA: "old"}, Sequence: 1}
	next := old
	next.ID, next.ObjectSHA, next.Sequence, next.Origin.Trigger = "new", "new", 2, model.TriggerBranch
	if err := CheckHoldSupersession(old, next); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*Run){
		func(r *Run) { r.Repo = "origin/other/repo" }, func(r *Run) { r.Ref = "refs/heads/other" }, func(r *Run) { r.Sequence = 1 }, func(r *Run) { r.ObjectSHA = old.ObjectSHA }, func(r *Run) { r.Origin.Trigger = model.TriggerSchedule }, func(r *Run) { r.Origin.ResumedFrom = "prior" },
		func(r *Run) { r.Origin.RerunOf = "prior" },
	} {
		bad := next
		change(&bad)
		if err := CheckHoldSupersession(old, bad); err == nil {
			t.Fatal("unrelated run proved supersession", bad)
		}
	}
}
