package stateport

import (
	"encoding/json"
	"strconv"

	"github.com/oberthci/oberth/internal/model"
)

func (run Run) FinishedEventData() json.RawMessage {
	if run.ScheduleSkipped {
		return json.RawMessage(`{"schedule_skipped":true}`)
	}
	if run.Origin.Resumed() {
		data, _ := json.Marshal(map[string]string{"resumed_from": run.Origin.ResumedFrom})
		return data
	}
	return nil
}

// MissingRunFinished supplies the terminal observation when the writer has no caller events.
func MissingRunFinished(run Run, events []EventWrite) (EventWrite, bool) {
	if len(events) != 0 {
		return EventWrite{}, false
	}
	reason := run.DisplayReason
	if reason == "" {
		reason = "run " + string(run.Status)
	}
	kind := string(model.EventRunFinished)
	event := model.AgentEvent{Kind: kind, At: *run.FinishedAt, Repo: run.Repo, RunID: run.ID, Ref: run.Ref,
		ObjectSHA: run.ObjectSHA, CommitSHA: run.CommitSHA, Summary: reason}
	event.Data = run.FinishedEventData()
	return EventWrite{Event: event, Dedupe: kind + ":" + run.ID + ":" + strconv.FormatInt(run.Revision, 10)}, true
}
