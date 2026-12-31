package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func acceptance(input stateport.Acceptance) (acceptedBinding, admissioncontract.PreparedView, error) {
	var view admissioncontract.PreparedView
	if input.Prepared == nil {
		if err := validateRejected(input); err != nil {
			return acceptedBinding{}, view, err
		}
	} else {
		if input.Rejected != nil {
			return acceptedBinding{}, view, refuse(invalid, nil)
		}
		view = input.Prepared.View()
		if err := validateAcceptance(input.Request, view); err != nil {
			return acceptedBinding{}, view, err
		}
		if err := validatePlan(view.Plan); err != nil {
			return acceptedBinding{}, view, err
		}
	}
	return bindingFor(input, view), view, nil
}

func validatePlan(plan admissioncontract.Plan) error {
	if len(plan.Entries) > admissioncontract.MaxPlanEntries || len(encode(plan)) > admissioncontract.MaxPlanBytes {
		return refuse(invalid, nil)
	}
	seen := make(map[string]bool, len(plan.Entries))
	for _, entry := range plan.Entries {
		if seen[entry.Path] {
			return refuse(invalid, nil)
		}
		seen[entry.Path] = true
	}
	return nil
}

func (s *Store) insertRun(ctx context.Context, tx *sql.Tx, input stateport.Acceptance) (stateport.Run, error) {
	r := input.Request
	issueSource, err := rerunIssueSource(ctx, tx, input)
	if err != nil {
		return stateport.Run{}, err
	}
	repoID, err := repositoryNumber(ctx, tx, r.Repo)
	if err != nil {
		return stateport.Run{}, err
	}
	result := s.admittedRun(input, repoID)
	if input.Resume != nil {
		origin, err := resumeOrigin(ctx, tx, input)
		if err != nil {
			return stateport.Run{}, err
		}
		result.Origin.ResumedFrom, result.Origin.ResumeUID, result.Origin.WorkflowName = origin.ResumedFrom, origin.ResumeUID, origin.WorkflowName
		result.Origin.ResumePlan, result.Origin.Assisted = origin.ResumePlan, true
		result.Origin.AssistanceExclusion = origin.AssistanceExclusion
		if len(r.CommitIssueIDs) == 0 {
			issueSource = origin.ResumedFrom // The repair goes on with the same work.
		}
	}
	admission, err := storeAdmission(ctx, tx, input.Prepared)
	if err != nil {
		return stateport.Run{}, err
	}
	inserted, err := tx.ExecContext(ctx, `INSERT INTO runs(id,repo_id,ref,status,release,origin,summary,admission,step_count,steps_planned_exact,
steps_pending,findings)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, result.ID, repoID, r.Ref, result.Status, input.Release, encode(result.Origin),
		encode(result.RunSummary), admission, result.Total, result.Exact, result.Pending, encode(result.Findings))
	if err != nil {
		return stateport.Run{}, refuse(conflict, err)
	}
	if err := persistChild(ctx, tx, input, repoID); err != nil {
		return stateport.Run{}, err
	}
	result.Sequence, err = inserted.LastInsertId()
	if err != nil {
		return result, databaseError(err)
	}
	if issueSource != "" {
		return result, copyRunIssues(ctx, tx, result.ID, issueSource)
	}
	return result, recordRunIssues(ctx, tx, result.ID, r)
}

func repositoryNumber(ctx context.Context, tx *sql.Tx, canonical string) (int64, error) {
	var id int64
	err := tx.QueryRowContext(ctx, `SELECT id FROM repositories WHERE canonical=?`, canonical).Scan(&id)
	return id, databaseError(err)
}

func loadRun(ctx context.Context, tx *sql.Tx, id string) (stateport.Run, error) {
	return readRun(ctx, tx, id, true)
}

const runReadPrefix = `SELECT repo_id,sequence,revision,` + qualifiedRunSummary + `,origin,`
const runReadCounts = `,admission IS NOT NULL AND length(admission)>0,evidence_complete,release,step_count,
steps_planned_exact,steps_pending,steps_queued,steps_running,steps_passed,steps_failed,steps_skipped,
steps_unknown,findings,`

const runReadSuffix = runReadCounts + `'' FROM runs WHERE id=?`

// Materialize just the selected run and share the validated binary admission
// across the summary qualification, plan projection and frozen default ref.
var runViewQuery = makeRunViewQuery("") //nolint:gochecknoglobals // Immutable SQL.

const runViewFullPlan = `json_extract(origin,'$.assist_requested')=1 AND length(admission)>0`

var stepsRunViewQuery = makeRunViewQuery(",CASE WHEN " + runViewFullPlan + " THEN 1 ELSE 0 END") //nolint:gochecknoglobals // Immutable SQL with a projection completeness flag.

func makeRunViewQuery(extra string) string {
	binary := strings.NewReplacer(runAdviceBody, "runs.advice_body",
		"json_extract(runs.advice_body,", "jsonb_extract(runs.advice_body,", "json_each(", "jsonb_each(")
	body := strings.Replace(runAdviceBody, "THEN runs.admission END", "THEN CAST(runs.admission AS TEXT) END", 1)
	prefix := strings.Replace(runReadPrefix, "jsonb_each(runs.admission,", "jsonb_each(coalesce(runs.advice_body,runs.admission),", 1)
	column := `CASE WHEN ` + runViewFullPlan + `
THEN json_set('{}','$.plan',json_extract(coalesce(advice_body,admission),'$.plan')) ELSE ` + runAdviceAdmission + ` END`
	return `WITH selected AS MATERIALIZED (SELECT runs.*, jsonb(` + body + `) AS advice_body FROM runs WHERE id=?)
` + prefix + binary.Replace(column+runReadCounts+runDefaultBranch) + extra + ` FROM selected AS runs`
}

func readRun(ctx context.Context, tx *sql.Tx, id string, admissionBody bool) (stateport.Run, error) {
	query := runViewQuery
	if admissionBody {
		query = runReadPrefix + "admission" + runReadSuffix
	}
	return scanRun(ctx, tx, tx.QueryRowContext(ctx, query, id))
}

func scanRun(ctx context.Context, tx *sql.Tx, row *sql.Row) (stateport.Run, error) {
	return scanRunWith(ctx, tx, row, runScan{resolve: resolvePayloadJSON})
}

type runScan struct {
	resolve payloadResolver
	extra   []any
}

func scanRunWith(ctx context.Context, tx *sql.Tx, row *sql.Row, projection runScan) (stateport.Run, error) {
	var r stateport.Run
	var summary, origin, findings string
	var admission []byte
	destinations := []any{&r.RepositoryID, &r.Sequence, &r.Revision, &summary, &origin, &admission, &r.HasAdmission, &r.EvidenceComplete,
		&r.Release, &r.Total, &r.Exact, &r.Pending, &r.Queued, &r.Running, &r.Passed, &r.Failed, &r.Skipped, &r.Unknown, &findings, &r.DefaultBranchRef}
	err := row.Scan(append(destinations, projection.extra...)...)
	if err != nil {
		return r, databaseError(err)
	}
	admission, err = projection.resolve(ctx, tx, admission, "admission")
	if err != nil {
		return r, err
	}
	counts := r.LogicalStepCounts
	if len(admission) == 0 {
		admission = []byte(`{}`)
	}
	for _, pair := range []struct {
		body   []byte
		target any
		record storedRecord
	}{{[]byte(summary), &r.RunSummary, runRecord}, {[]byte(origin), &r.Origin, runRecord}, {admission, &r.Admission, admissionRecord}, {[]byte(findings), &r.Findings, runRecord}} {
		if err := json.Unmarshal(pair.body, pair.target); err != nil {
			return r, undecodable(pair.record, err)
		}
	}
	r.LogicalStepCounts = counts
	return r, nil
}

// Run returns a consistent admission/evidence snapshot for one exact identity.
func (s *Store) Run(ctx context.Context, id string) (stateport.Run, error) {
	tx, err := s.readers.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return stateport.Run{}, databaseError(err)
	}
	defer func() { _ = tx.Rollback() }()
	r, err := loadRun(ctx, tx, id)
	if err == nil {
		err = readAssistHistory(ctx, tx, &r)
	}
	if err == nil && r.Origin.RerunOf != "" {
		err = readRerunAuthority(ctx, tx, &r)
	}
	return r, err
}

const timestampFormat = "2006-01-02T15:04:05.000000000Z07:00"

func terminal(status stepmodel.RunStatus) bool {
	return status == stepmodel.RunPassed || status == stepmodel.RunFailed || status == stepmodel.RunCancelled
}
func validRef(ref string) bool {
	return sourcecontract.ValidatePublicRef(ref) == nil
}

func validateAcceptance(r model.CIRequest, view admissioncontract.PreparedView) error {
	if r.CommitSHA == nil {
		return refuse(invalid, nil)
	}
	if err := validateRequest(r); err != nil {
		return err
	}
	return validatePreparedBinding(r, view)
}
func validatePreparedBinding(r model.CIRequest, view admissioncontract.PreparedView) error {
	if view.Digest == "" || view.RunID == "" || view.Repository != r.Repo || view.Ref != r.Ref || view.ObjectSHA != r.ObjectSHA ||
		view.CommitSHA != *r.CommitSHA || view.Trigger != r.Trigger || view.ScheduleEntry != r.ScheduleEntry {
		return refuse(invalid, nil)
	}
	if r.RequestedFile != "" && r.RequestedFile != view.SelectedFile {
		return refuse(invalid, nil)
	}
	return nil
}

// admittedRun constructs the immutable acceptance projection from the sealed input.
func (s *Store) admittedRun(input stateport.Acceptance, repoID int64) stateport.Run {
	r := input.Request
	result := stateport.Run{
		RepositoryID: repoID,
		Release:      input.Release,
		RunSummary: stepmodel.RunSummary{

			Repo:      r.Repo,
			Ref:       r.Ref,
			ObjectSHA: r.ObjectSHA,
			CommitSHA: r.CommitSHA,
			Status:    stepmodel.RunQueued,
			CreatedAt: s.options.Clock().UTC(),
		},
		Origin: model.RunOrigin{RunCause: model.RunCause{
			Actor:           r.Actor.Identity,
			Trigger:         r.Trigger,
			ScheduleEntry:   r.ScheduleEntry,
			AssistRequested: r.Assist != nil && *r.Assist,
			AssistDefault:   r.AssistDefault,
			RerunOf:         input.RerunOf,
			ReviewOnly:      r.ReviewOnly,
		}, RequestedFile: r.RequestedFile, ResumeFallback: r.ResumeFallback, ResumeFallbackDetail: r.ResumeFallbackDetail},
		Revision: 1,
	}
	applyAdmission(&result, input)
	if input.Child != nil {
		result.Origin.WorkflowName = input.Child.Run.Workflow.Name
		result.Origin.WorkflowUID = input.Child.Run.Workflow.UID
	}
	return result
}

func storeAdmission(ctx context.Context, tx *sql.Tx, prepared *admissioncontract.PreparedAdmission) (any, error) {
	if prepared == nil {
		return nil, nil
	}
	body, err := json.Marshal(prepared)
	if err != nil {
		return nil, refuse(invalid, err)
	}
	return storePayloadJSON(ctx, tx, body, "admission")
}
