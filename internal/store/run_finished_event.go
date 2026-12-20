package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func (s *Store) writeMissingRunFinished(ctx context.Context, tx *sql.Tx, run stateport.Run, events []stateport.EventWrite) error {
	if len(events) != 0 {
		return nil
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
	dedupe := kind + ":" + run.ID + ":" + strconv.FormatInt(run.Revision, 10)
	_, err := s.insertEvent(ctx, tx, stateport.EventWrite{Event: event, Dedupe: dedupe})
	return err
}
