package stateport

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// Only the automatic child uses its native workflow name as the run ID.
// Manual triggers and reruns may carry the same schedule entry.
func (r Run) ScheduleNotify() model.ScheduleNotify {
	if r.HasAdmission && r.Origin.Trigger == model.TriggerSchedule && r.Origin.WorkflowName == r.ID && r.Origin.RerunOf == "" && r.Origin.ScheduleEntry != "" {
		return r.Admission.Plan.Notify
	}
	return model.ScheduleNotify{}
}

func (r Run) CIOrigin() string {
	if r.ScheduleNotify().IssueOnFailure {
		return "schedule:" + r.Origin.ScheduleEntry + ":" + r.Admission.SelectedFile
	}
	return "ci"
}

// CIProjectionKey keeps branch keys intact. A colon cannot occur in a Git ref
// or schedule entry, so the entry/file/ref tuple has an unambiguous boundary.
func (r Run) CIProjectionKey() string {
	if origin := r.CIOrigin(); origin != "ci" {
		return origin + ":" + r.Ref
	}
	return r.Ref
}

func (r Run) CIOutcome(now time.Time) model.CIIssueOutcome {
	o := model.CIIssueOutcome{Repo: r.Repo, Ref: r.Ref, RunID: r.ID, Passed: r.Status == stepmodel.RunPassed, At: now, Origin: r.CIOrigin()}
	if o.Origin == "ci" {
		body, _ := json.Marshal(r.Failure)
		o.Body = string(body)
		return o
	}
	o.Schedule = r.Origin.ScheduleEntry
	why := r.DisplayReason
	if o.Passed {
		why = "recovered"
	} else if r.Failure != nil {
		step := r.Failure.Step
		if step == "" {
			step = r.Failure.Name
		}
		why = fmt.Sprintf("%s (%s) %s", step, r.Failure.Class, why)
	}
	o.Body = fmt.Sprintf("[Run %s](/runs/%s) · %s · %s · %s · %s", r.ID, r.ID, now.UTC().Format(time.RFC3339), r.Admission.SelectedFile, r.ObjectSHA, why)
	return o
}

func (r Run) ScheduleIssueEvent(issue model.Issue) EventWrite {
	summary := "Scheduled workflow failed"
	if issue.State == model.IssueClosed {
		summary = "Scheduled workflow recovered"
	}
	return EventWrite{Dedupe: "schedule-issue:" + r.ID, Event: model.AgentEvent{Kind: string(model.EventIssueUpdated), At: issue.UpdatedAt, Repo: r.Repo, Upstream: issue.Upstream, IssueID: issue.ID, RunID: r.ID, Ref: r.Ref, Summary: summary}}
}
