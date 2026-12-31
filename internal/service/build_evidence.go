package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/workflowpolicy"
)

// BuildEvidenceRuns supplies immutable admissions and retained step evidence.
type BuildEvidenceRuns interface {
	Runs(context.Context, stateport.RunFilter) ([]stateport.Run, error)
	Run(context.Context, string) (stateport.Run, error)
	Steps(context.Context, string) ([]stepmodel.RunStep, error)
}

// ErrBuildEvidenceLimit identifies a bounded history scan without a decision.
var ErrBuildEvidenceLimit = errors.New("build evidence scan limit reached")

type buildEvidence struct{ runs BuildEvidenceRuns }

// LatestBuild selects the decisive branch build for promotion.
func LatestBuild(ctx context.Context, runs BuildEvidenceRuns, repo, commit string) ([]stateport.Run, error) {
	return (buildEvidence{runs: runs}).latestBuild(ctx, repo, commit, model.TriggerBranch)
}

// LatestReleaseBuild considers all triggers, including promotion result builds.
func LatestReleaseBuild(ctx context.Context, runs BuildEvidenceRuns, repo, commit string) ([]stateport.Run, error) {
	return (buildEvidence{runs: runs}).latestBuild(ctx, repo, commit, "")
}

// Select build evidence within the caller's eligible history.
// Only neutral cancellations with compatible admissions may be skipped.
// A newer failure blocks an older pass; unfinished builds still refuse.
// A rejected build admission remains a failed build, without a sealed file.
// Read at most two pages (400 runs); older evidence requires a fresh build.
func (s buildEvidence) latestBuild(ctx context.Context, repo, commit string, trigger model.RunTrigger) ([]stateport.Run, error) {
	filter := stateport.RunFilter{Repositories: []string{repo}, CommitSHA: commit, Trigger: trigger, Limit: stateport.RunPageLimit}
	var newest *stateport.Run
	for range 2 {
		rows, err := s.runs.Runs(ctx, filter)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			filter.Before = row.Sequence
			candidate, err := s.eligibleBuild(ctx, row, newest)
			if err != nil {
				return nil, err
			}
			if candidate == nil {
				continue
			}
			if candidate.Status == stepmodel.RunCancelled {
				if newest == nil {
					newest = candidate
				}
				continue
			}
			return decisiveBuildEvidence(*candidate), nil
		}
		if len(rows) < filter.Limit {
			return nil, nil
		}
	}
	return nil, publicerr.New(publicerr.Unavailable, "Build evidence scan limit reached.", "Run build.yaml again for this commit, then retry promotion.", ErrBuildEvidenceLimit)
}

func decisiveBuildEvidence(r stateport.Run) []stateport.Run {
	// Unknown workflow identity stops reuse, including older passes.
	// The policy may instead require fresh promotion CI.
	if r.HasAdmission && r.Admission.SelectedFile == "" {
		return nil
	}
	return []stateport.Run{r}
}

// A resumed or optional run is no build evidence. Inspect cancellation only
// after loading its admission; it may retain failures or a new pipeline version.
func (s buildEvidence) eligibleBuild(ctx context.Context, row stateport.Run, newest *stateport.Run) (*stateport.Run, error) {
	if irrelevantBuild(row) {
		return nil, nil
	}
	row, err := s.buildEvidenceRun(ctx, row)
	if err != nil || row.Admission.SelectedFile != "" && optionalWorkflow(row) {
		return nil, err
	}
	if newest != nil && !sameBuildInputs(*newest, row) {
		return nil, buildEvidenceRefusal(*newest, "Build workflow inputs changed.", "Older run: "+row.ID+"; its workflow inputs differ or are unavailable.")
	}
	if row.Status == stepmodel.RunCancelled {
		if err := s.neutralCancellation(ctx, row); err != nil {
			return nil, err
		}
	}
	return &row, nil
}

// Skip explicit reproductions regardless of outcome, even after later
// pushes change the set of pushers. Ordinary reruns retain their effect.
func irrelevantBuild(row stateport.Run) bool {
	return row.Release || row.Origin.Resumed() || row.Origin.ReviewOnly ||
		!row.HasAdmission && row.Origin.Trigger != model.TriggerBranch ||
		requestedOptionalWorkflow(row.Origin.RequestedFile)
}

func buildInputsKnown(r stateport.Run) bool {
	return r.HasAdmission && r.Admission.SelectedFile == workflowpolicy.BuildFile && r.Admission.Workflow != nil && r.Admission.FileBlob != ""
}

// FileBlob pins the authored pipeline at this commit. Defaults and template
// snapshots pin live inputs; admission/spec digests also contain run identities.
func sameBuildInputs(a, b stateport.Run) bool {
	if !buildInputsKnown(a) || !buildInputsKnown(b) {
		return false
	}
	inputs := func(r stateport.Run) (any, error) {
		body, err := json.Marshal([]any{r.Admission.SelectedFile, r.Admission.FileBlob, r.Admission.Defaults, r.Admission.Templates})
		if err != nil {
			return nil, err
		}
		decoder := json.NewDecoder(bytes.NewReader(body))
		decoder.UseNumber()
		var snapshot any
		err = decoder.Decode(&snapshot)
		return snapshot, err
	}
	x, errA := inputs(a)
	y, errB := inputs(b)
	return errA == nil && errB == nil && reflect.DeepEqual(x, y)
}

func (s buildEvidence) neutralCancellation(ctx context.Context, r stateport.Run) error {
	incomplete := func() error {
		return buildEvidenceRefusal(r, "Cancelled build evidence incomplete.", "A neutral cancellation could not be established.")
	}
	if !buildInputsKnown(r) || !r.Admission.Plan.Exact || !r.Exact {
		return incomplete()
	}
	steps, err := s.runs.Steps(ctx, r.ID)
	if err != nil {
		return err
	}
	if !completeBuildSteps(r, steps) {
		return incomplete()
	}
	if r.Failure != nil && r.Failure.Class != stepmodel.FailureCancelled {
		return buildEvidenceRefusal(r, "Cancelled build retains a failure.", "The retained run failure blocks older passing evidence.")
	}
	for _, step := range steps {
		if cancelledStepFailure(step) {
			return buildEvidenceRefusal(r, "Cancelled build has failed steps.", "Step: "+step.Path+"; retained failure blocks older passing evidence.")
		}
		if !settledBuildStep(step) {
			return incomplete()
		}
	}
	return nil
}

func completeBuildSteps(r stateport.Run, steps []stepmodel.RunStep) bool {
	counts, err := stepmodel.CountSteps(steps, true)
	if err != nil || len(steps) == 0 || counts != r.LogicalStepCounts || !stateport.ValidNativeSteps(r.Admission.Plan, steps) || !stateport.NativeStepsExact(r.Admission.Plan, steps) {
		return false
	}
	for _, entry := range r.Admission.Plan.Entries {
		if !entry.Dynamic && !slices.ContainsFunc(steps, func(s stepmodel.RunStep) bool { return s.Path == entry.Path }) {
			return false
		}
	}
	return true
}

func cancelledStepFailure(step stepmodel.RunStep) bool {
	return step.Status == stepmodel.StepFailed || step.FailureClass != "" && step.FailureClass != stepmodel.FailureCancelled || slices.ContainsFunc(step.Attempts, func(a stepmodel.StepAttempt) bool { return a.Status == stepmodel.StepFailed })
}

func settledBuildStep(step stepmodel.RunStep) bool {
	settled := func(s stepmodel.StepStatus) bool { return s == stepmodel.StepPassed || s == stepmodel.StepSkipped }
	return settled(step.Status) && !slices.ContainsFunc(step.Attempts, func(a stepmodel.StepAttempt) bool { return !settled(a.Status) })
}

func buildEvidenceRefusal(r stateport.Run, reason, detail string) error {
	problem := publicerr.New(publicerr.Forbidden, reason, "Run fresh unassisted build.yaml for this commit, then retry promotion.", nil)
	problem.Detail = "Run: " + r.ID + "\nStatus: " + string(r.Status) + "\n" + detail + "\nNext: " + problem.Remedy()
	return problem
}

func (s buildEvidence) buildEvidenceRun(ctx context.Context, row stateport.Run) (stateport.Run, error) {
	if row.HasAdmission {
		return s.runs.Run(ctx, row.ID)
	}
	return row, nil
}

// List projections preserve the request but omit the selected admission file.
func requestedOptionalWorkflow(file string) bool {
	return file != "" && file != workflowpolicy.BuildFile
}

func optionalWorkflow(r stateport.Run) bool {
	return requestedOptionalWorkflow(r.Origin.RequestedFile) || r.HasAdmission && r.Admission.SelectedFile != workflowpolicy.BuildFile
}
