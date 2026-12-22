package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// SaveProgress persists the native projector's complete result without a control revision.
func (s *Store) SaveProgress(ctx context.Context, id string, p stateport.Progress) error {
	return s.observe(ctx, func(tx *sql.Tx) error {
		if p.Resume != nil {
			if p.Steps != nil {
				return refuse(invalid, nil)
			}
			return s.saveResumeAvailability(ctx, tx, id, *p.Resume)
		}
		return s.saveNativeProgress(ctx, tx, id, p)
	})
}

func (s *Store) saveNativeProgress(ctx context.Context, tx *sql.Tx, id string, p stateport.Progress) error {
	steps := p.Steps
	before, err := s.mutableProgress(ctx, tx, id)
	if err != nil {
		return err
	}
	if !before.run.HasAdmission {
		return refuse(noAdmission, nil)
	}
	if err := retainsProgressAttempts(before.steps, steps); err != nil {
		return err
	}
	plan := before.run.Admission.Plan
	if !stateport.ValidNativeSteps(plan, steps) || publicerr.CheckMessage(p.Waiting, 40) != nil {
		return refuse(invalid, nil)
	}
	steps = stateport.PlanSteps(plan, steps)
	counts, err := stepmodel.CountSteps(steps, stateport.NativeStepsExact(plan, steps))
	if err != nil {
		return refuse(invalid, err)
	}
	p.Steps = steps
	next := projectNativeProgress(before.run, p)
	next.LogicalStepCounts = counts
	sameSummary := encode(before.run.RunSummary) == encode(next.RunSummary)
	sameSteps, err := sameProgressSteps(before.steps, steps)
	if err != nil {
		return err
	}
	if sameSteps && sameSummary {
		return unchanged{}
	}
	if err := s.writeNativeProjection(ctx, tx, nativeProjectionWrite{id: id, steps: steps, summary: next.RunSummary, sameSummary: sameSummary}); err != nil {
		return err
	}
	return s.progressEvent(ctx, tx, next)
}

func (s *Store) mutableProgress(ctx context.Context, tx *sql.Tx, id string) (progressSnapshot, error) {
	before, err := s.readProgress(ctx, tx, id)
	if err != nil {
		return before, err
	}
	return before, err
}

func sameProgressSteps(previous string, steps []stepmodel.RunStep) (bool, error) {
	if previous == "" {
		return false, nil
	}
	if previous == encode(steps) {
		return true, nil
	}
	var before []stepmodel.RunStep
	if err := json.Unmarshal([]byte(previous), &before); err != nil {
		return false, undecodable(stepsRecord, err)
	}
	return stateport.EqualStepFacts(before, steps), nil
}

func (s *Store) writeProgressSummary(ctx context.Context, tx *sql.Tx, id string, summary stepmodel.RunSummary) error {
	if _, err := s.progressExec(ctx, tx, `UPDATE runs SET status=?,summary=? WHERE id=?`, summary.Status, encode(summary), id); err != nil {
		return databaseError(err)
	}
	_, err := s.progressExec(ctx, tx, progressCountsSQL, progressCountsArgs(id, summary.LogicalStepCounts)...)
	return databaseError(err)
}

// projectNativeProgress sets the run's start from its earliest started step and, while
// the run is unfinished, its queued or running status and reason by the rule
// of stepmodel.Progress. A finished run keeps its status and reason.
func projectNativeProgress(r stateport.Run, p stateport.Progress) stateport.Run {
	r.StartedAt = stepmodel.RunStart(r.StartedAt, p.Steps)
	if !terminal(r.Status) {
		r.Status, r.DisplayReason = stepmodel.Progress(r.Status, r.DisplayReason, p.Steps, p.Waiting)
		r.Diagnostic = p.DiagnosticFor(r.DisplayReason)
	} else {
		r.Diagnostic = p.ReportDiagnostic(r.Diagnostic)
	}
	return r
}

// Steps returns the saved projection verbatim, or the plan and evidence before observation.
func (s *Store) Steps(ctx context.Context, id string) ([]stepmodel.RunStep, error) {
	tx, err := s.readers.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, databaseError(err)
	}
	defer func() { _ = tx.Rollback() }()
	var body sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT n.value FROM runs r LEFT JOIN native_steps n ON n.run_id=r.id WHERE r.id=?`, id).Scan(&body)
	if err != nil {
		return nil, databaseError(err)
	}
	if body.Valid {
		var steps []stepmodel.RunStep
		if err = json.Unmarshal([]byte(body.String), &steps); err != nil {
			return nil, undecodable(stepsRecord, err)
		}
		return steps, nil
	}
	var completePlan bool
	r, err := scanRunWith(ctx, tx, tx.QueryRowContext(ctx, stepsRunViewQuery, id), runScan{resolve: resolvePayloadJSON, extra: []any{&completePlan}})
	if err != nil {
		return nil, err
	}
	// Assisted views already decoded the complete plan. Keep the original read
	// for partial views and empty/missing plans, including its refusal semantics.
	if r.HasAdmission && (!completePlan || len(r.Admission.Plan.Entries) == 0) {
		r.Admission.Plan, err = readPlan(ctx, tx, id)
		if err != nil {
			return nil, err
		}
	}
	nodes, err := readNodes(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	return stateport.ProjectSteps(r, nodes), nil
}

// FailedStepStarts reads the timing inputs for retry advice without decoding step details.
func (s *Store) FailedStepStarts(ctx context.Context, id string) ([]*time.Time, error) {
	var body []byte
	err := s.readers.QueryRowContext(ctx, `SELECT (
 SELECT json_group_array(json_extract(step.value,'$.started_at')) FROM json_each(n.value) step
 WHERE json_extract(step.value,'$.status')='failed')
 FROM native_steps n WHERE n.run_id=?`, id).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		// Older evidence can still be projected from the saved plan and nodes.
		steps, err := s.Steps(ctx, id)
		return stepmodel.FailedStepStarts(steps), err
	}
	if err != nil {
		return nil, databaseError(err)
	}
	var starts []*time.Time
	if err := json.Unmarshal(body, &starts); err != nil {
		return nil, undecodable(stepsRecord, err)
	}
	return starts, nil
}

// Nodes returns independently retained native evidence from one snapshot.
func (s *Store) Nodes(ctx context.Context, id string) ([]stateport.Node, error) {
	tx, err := s.readers.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, databaseError(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = loadRun(ctx, tx, id); err != nil {
		return nil, err
	}
	return readNodes(ctx, tx, id)
}

// AdvanceNative invalidates evidence completion without changing the terminal result.
func (s *Store) AdvanceNative(ctx context.Context, id string) error {
	return s.observe(ctx, func(tx *sql.Tx) error {
		if err := s.runChange(ctx, tx, id); err != nil {
			return err
		}
		if _, err := readPlan(ctx, tx, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE runs SET evidence_complete=0 WHERE id=?`, id)
		return databaseError(err)
	})
}

type nativeProjectionWrite struct {
	id          string
	steps       []stepmodel.RunStep
	summary     stepmodel.RunSummary
	sameSummary bool
}

func (s *Store) writeNativeProjection(ctx context.Context, tx *sql.Tx, row nativeProjectionWrite) error {
	if _, err := s.progressExec(ctx, tx, `INSERT INTO native_steps VALUES(?,?) ON CONFLICT(run_id) DO UPDATE SET value=excluded.value`, row.id, encode(row.steps)); err != nil {
		return databaseError(err)
	}
	if !row.sameSummary {
		return s.writeProgressSummary(ctx, tx, row.id, row.summary)
	}
	return nil
}

func retainsProgressAttempts(body string, steps []stepmodel.RunStep) error {
	var previous []stepmodel.RunStep
	if body != "" {
		if err := json.Unmarshal([]byte(body), &previous); err != nil {
			return undecodable(stepsRecord, err)
		}
	}
	if !stateport.RetainsAttemptNumbers(previous, steps) {
		return refuse(nodeBinding, nil)
	}
	return nil
}

func (s *Store) saveResumeAvailability(ctx context.Context, tx *sql.Tx, id string, fact model.ResumeAvailability) error {
	r, err := readRun(ctx, tx, id, false)
	if err != nil {
		return err
	}
	if !r.HasAdmission || fact.UID == "" || fact.UID != r.Origin.NativeUID() {
		return refuse(nodeBinding, nil)
	}
	if r.Origin.ResumeAvailability == fact {
		return unchanged{}
	}
	r.Origin.ResumeAvailability = fact
	if err = s.runChange(ctx, tx, id); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE runs SET origin=? WHERE id=?`, encode(r.Origin), id)
	return databaseError(err)
}
