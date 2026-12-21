package stateport

import (
	"encoding/json"
	"strconv"

	"github.com/oberthci/oberth/internal/model"
)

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
	if run.Origin.Resumed() {
		event.Data, _ = json.Marshal(map[string]string{"resumed_from": run.Origin.ResumedFrom})
	}
	return EventWrite{Event: event, Dedupe: kind + ":" + run.ID + ":" + strconv.FormatInt(run.Revision, 10)}, true
}
