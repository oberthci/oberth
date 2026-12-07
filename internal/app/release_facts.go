package app

import (
	"context"
	"errors"
	"strings"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/gitoid"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/workflowpolicy"
	"golang.org/x/mod/semver"
)

// ReleaseRuns reads the server's existing run history and immutable admissions.
type ReleaseRuns interface {
	service.BuildEvidenceRuns
}

// VerifiedReleaseFacts uses the ancestry decision's exact head and stored build
// result. Successful and in-flight releases define the MAJOR.MINOR line's version floor;
// a version any earlier release run used is not released again.
func VerifiedReleaseFacts(ctx context.Context, r Request, file string, runs ReleaseRuns) (admissioncontract.ReleaseFacts, error) {
	if r.Original != nil {
		return retainedReleaseFacts(ctx, r, file, runs)
	}
	facts := admissioncontract.ReleaseFacts{Version: strings.TrimPrefix(r.Ref.Name, "refs/tags/"), TestedCommit: r.Ref.CommitSHA, DefaultCommit: r.ReleaseHead.CommitSHA}
	if !r.Release || r.Trigger != model.TriggerTag || !workflowpolicy.IsReleaseVersion(facts.Version) {
		return facts, refusal("release_version", nil)
	}
	if !gitoid.Valid(facts.DefaultCommit) {
		return facts, refusal("release_head", nil)
	}
	if err := newerRelease(ctx, releaseVersion{r.Repository, facts.Version, true}, runs); err != nil {
		return facts, err
	}
	if err := passedBuild(ctx, r, runs); err != nil {
		return facts, err
	}
	facts.BuildStatus = string(stepmodel.RunPassed)
	return facts, nil
}

// releaseVersion is a proposed release. A fresh one, unlike a rerun, also
// refuses a version any earlier release run used: its tag is on the forge.
type releaseVersion struct {
	repo, version string
	fresh         bool
}

// blockedBy refuses the proposed release when a recorded release run holds
// its version or a newer one in the same MAJOR.MINOR line.
func (v releaseVersion) blockedBy(row stateport.Run) error {
	known := strings.TrimPrefix(row.Ref, "refs/tags/")
	if !row.Release || !workflowpolicy.IsReleaseVersion(known) || semver.MajorMinor(v.version) != semver.MajorMinor(known) {
		return nil
	}
	active := row.Status == stepmodel.RunPassed || row.Status == stepmodel.RunQueued || row.Status == stepmodel.RunRunning
	if active && workflowpolicy.CompareReleaseVersions(v.version, known) <= 0 {
		m := messages()["release_old"]
		cause := publicerr.New(publicerr.InvalidInput, m.reason, m.remedy, nil)
		refused := refusal("release_old", cause)
		refused.Detail = "Blocking release: " + known + "."
		cause.Context = []string{refused.Detail}
		return refused
	}
	if v.fresh && known == v.version {
		return refusal("release_used", nil)
	}
	return nil
}

func newerRelease(ctx context.Context, v releaseVersion, runs ReleaseRuns) error {
	filter := stateport.RunFilter{Repositories: []string{v.repo}, Trigger: model.TriggerTag, Limit: stateport.RunPageLimit}
	for {
		rows, err := runs.Runs(ctx, filter)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if err := v.blockedBy(row); err != nil {
				return err
			}
			filter.Before = row.Sequence
		}
		if len(rows) < filter.Limit {
			return nil
		}
	}
}

func passedBuild(ctx context.Context, r Request, runs ReleaseRuns) error {
	rows, err := service.LatestReleaseBuild(ctx, runs, r.Repository, r.Ref.CommitSHA)
	if errors.Is(err, service.ErrBuildEvidenceLimit) {
		return releaseEvidenceRefusal("release_limit", err)
	}
	if err != nil {
		if publicerr.Classify(err).Code() == publicerr.Forbidden {
			return releaseEvidenceRefusal("release_build", err)
		}
		return err
	}
	if len(rows) == 0 || !rows[0].HasAdmission || rows[0].Admission.SelectedFile != workflowpolicy.BuildFile || rows[0].Status != stepmodel.RunPassed || rows[0].Origin.HasAssistance() {
		return releaseEvidenceRefusal("release_build", nil)
	}
	return nil
}

// Evidence selection is shared with promotion; the tag boundary owns guidance.
func releaseEvidenceRefusal(code string, err error) *Refusal {
	m := messages()[code]
	cause := publicerr.New(publicerr.InvalidInput, m.reason, m.remedy, err)
	if err != nil {
		evidence := publicerr.Classify(err)
		detail, _, _ := strings.Cut(evidence.Detail, "\nNext:")
		cause.Detail = evidence.Reason() + "\n" + detail + "\nNext: " + m.remedy
	}
	return refusal(code, cause)
}

func retainedReleaseFacts(ctx context.Context, r Request, file string, runs ReleaseRuns) (admissioncontract.ReleaseFacts, error) {
	old := *r.Original
	v := old.Admission
	if !sameReleaseRun(old, r, file) {
		return admissioncontract.ReleaseFacts{}, refusal("release_rerun", nil)
	}
	values := map[string]string{}
	for _, p := range v.Workflow.Spec.Arguments.Parameters {
		if admissioncontract.IsReleaseParameter(p.Name) && p.Value != nil {
			values[p.Name] = p.Value.String()
		}
	}
	facts := admissioncontract.ReleaseFacts{Version: values["version"], TestedCommit: values["release-tested-commit"], DefaultCommit: values["release-default-commit"], BuildStatus: values["release-build-status"]}
	if facts.Version != strings.TrimPrefix(v.Ref, "refs/tags/") ||
		!gitoid.Valid(facts.DefaultCommit) || facts.BuildStatus != string(stepmodel.RunPassed) {
		return facts, refusal("release_rerun", nil)
	}
	if err := newerRelease(ctx, releaseVersion{r.Repository, facts.Version, false}, runs); err != nil {
		return facts, err
	}
	if err := latestDelegatedRelease(ctx, r, runs); err != nil {
		return facts, err
	}
	return facts, nil
}

// Recheck under submission's repository fence: a request prepared before
// another rerun cannot select an older admission.
func latestDelegatedRelease(ctx context.Context, r Request, runs ReleaseRuns) error {
	if r.Actor.Admin {
		return nil
	}
	rows, err := runs.Runs(ctx, stateport.RunFilter{Repositories: []string{r.Repository}, Ref: r.Original.Admission.Ref, Limit: 1})
	if err != nil {
		return err
	}
	if len(rows) != 1 || rows[0].ID != r.Original.ID {
		return refusal("release_rerun", nil)
	}
	return nil
}

func sameReleaseRun(old stateport.Run, r Request, file string) bool {
	v := old.Admission
	return old.Release && r.Release && v.Workflow != nil &&
		v.Repository == r.Repository && v.Ref == r.Ref.Name && v.ObjectSHA == r.Ref.ObjectSHA &&
		v.CommitSHA == r.Ref.CommitSHA && v.Trigger == r.Trigger && v.SelectedFile == file &&
		old.Origin.AssistRequested == (r.Assist != nil && *r.Assist)
}
