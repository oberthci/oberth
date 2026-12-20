package store

import (
	"context"
	"database/sql"
	"strconv"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func (s *Store) writeDeletion(ctx context.Context, tx *sql.Tx, input stateport.BranchDeletion) ([]stateport.Obligation, error) {
	request := input.Request
	if err := s.releaseBranchClaims(ctx, tx, request); err != nil {
		return nil, err
	}
	repoID, err := repositoryNumber(ctx, tx, request.Repo)
	if err != nil {
		return nil, err
	}
	ids, err := cancellableRuns(ctx, tx, repoID, request.Ref)
	if err != nil {
		return nil, err
	}
	stops := make([]stateport.Obligation, 0, len(ids))
	for _, id := range ids {
		o, err := s.cancelDeleted(ctx, tx, id, request.Actor.Identity)
		if err != nil {
			return nil, err
		}
		stops = append(stops, o)
	}
	if err := s.appendAudit(ctx, tx, mutation{request.Actor.Identity, "branch.delete", "repository", request.Repo, request.Ref}); err != nil {
		return nil, err
	}
	return stops, s.writePublication(ctx, tx, input.Publication, "")
}

func (s *Store) cancelDeleted(ctx context.Context, tx *sql.Tx, id, actor string) (stateport.Obligation, error) {
	r, err := loadRun(ctx, tx, id)
	if err != nil {
		return stateport.Obligation{}, err
	}
	if r.Origin.AssistRequested || r.Origin.Assisted {
		if _, err := s.cancelRunHolds(ctx, tx, holdCancellation{run: r, actor: actor}); err != nil {
			return stateport.Obligation{}, err
		}
	}
	r.Status = stepmodel.RunCancelled
	r.DisplayReason = stateport.ReasonBranchDeleted
	r.FinishedAt = new(s.options.Clock().UTC())
	s.noteChange(stateport.Change{Repository: r.Repo, Run: r.ID})
	if _, err := tx.ExecContext(ctx, `UPDATE runs SET status=?,summary=?,revision=revision+1 WHERE id=?`, r.Status, encode(r.RunSummary),
		id); err != nil {
		return stateport.Obligation{}, databaseError(err)
	}
	o := stateport.Obligation{RunID: id, Kind: "stop"}
	err = tx.QueryRowContext(ctx, `INSERT INTO obligations VALUES(?,'stop',1,'Stop',?) ON CONFLICT(run_id,kind) DO UPDATE SET revision=revision+1,
value=CASE WHEN value='Terminate' THEN value ELSE 'Stop' END,actor=excluded.actor RETURNING revision,value,actor`, id, actor).Scan(&o.Revision, &o.Value, &o.Actor)
	if err != nil {
		return stateport.Obligation{}, databaseError(err)
	}
	if err := resolveRemainders(ctx, tx, id); err != nil {
		return o, err
	}
	kind := string(model.EventRunFinished)
	return o, s.writeEvents(ctx, tx, []stateport.EventWrite{{
		Dedupe: kind + ":" + r.ID + ":" + strconv.FormatInt(r.Revision, 10),
		Event: model.AgentEvent{Kind: kind, At: *r.FinishedAt, Repo: r.Repo, RunID: r.ID,
			Ref: r.Ref, ObjectSHA: r.ObjectSHA, CommitSHA: r.CommitSHA, Summary: r.DisplayReason},
	}})
}

func cancellableRuns(ctx context.Context, tx *sql.Tx, repoID int64, ref string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id FROM runs WHERE repo_id=? AND ref=? AND status IN ('queued','running')`, repoID, ref)
	if err != nil {
		return nil, databaseError(err)
	}
	ids := make([]string, 0)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return nil, databaseError(err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, databaseError(err)
	}
	if err := rows.Close(); err != nil {
		return nil, databaseError(err)
	}
	return ids, nil
}

func validateDeletion(input stateport.BranchDeletion) error {
	r, p := input.Request, input.Publication
	if err := validateRequest(r); err != nil {
		return err
	}
	if p.ID == "" || p.Actor != r.Actor.Identity || p.Repo != r.Repo || p.Ref != r.Ref || p.PreviousSHA == nil {
		return refuse(invalid, nil)
	}
	if p.ObjectSHA != "" || p.RunID != "" || p.PromotionID != "" || p.CommitSHA != nil || *p.PreviousSHA != r.PreviousSHA {
		return refuse(invalid, nil)
	}
	return nil
}
