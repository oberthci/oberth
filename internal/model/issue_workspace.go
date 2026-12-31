package model

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/publicerr"
)

// ForMilestoneCounts compares every milestone under the other list filters.
func (f IssueFilter) ForMilestoneCounts() IssueFilter {
	f.Milestone, f.Milestones, f.Unassigned = 0, nil, false
	return f
}

const (
	IssueLabelLimit  = 6
	IssueLabelLength = 20
)

// NormalizeIssueLabels returns a sorted set of short, lower-case labels.
func NormalizeIssueLabels(values []string) ([]string, error) {
	if len(values) > IssueLabelLimit {
		return nil, workspaceInvalid("too many labels", "Use at most six labels.")
	}
	var labels []string
	for _, value := range values {
		label, err := NormalizeIssueLabel(value)
		if err != nil {
			return nil, err
		}
		labels = append(labels, label)
	}
	slices.Sort(labels)
	return slices.Compact(labels), nil
}

func NormalizeIssueLabel(value string) (string, error) {
	value = strings.ToLower(value)
	for _, c := range value {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && !strings.ContainsRune(" .-:", c) {
			return "", workspaceInvalid("invalid label", "Use letters, digits, spaces, dots, hyphens or colons.")
		}
	}
	value = strings.Join(strings.Fields(value), " ")
	if len(value) == 0 || len(value) > IssueLabelLength {
		return "", workspaceInvalid("invalid label length", "Use 1 to 20 characters per label.")
	}
	return value, nil
}

func workspaceInvalid(reason, remedy string) error {
	return publicerr.New(publicerr.InvalidInput, reason, remedy, nil)
}

func issueDue(due string) error {
	if due == "" {
		return nil
	}
	if _, err := time.Parse(time.DateOnly, due); err != nil {
		return workspaceInvalid("invalid due date", "Use a date in YYYY-MM-DD format.")
	}
	return nil
}

func (v IssuePatch) validateWorkspace() error {
	_, err := NormalizeIssueLabels(v.Labels)
	errs := []error{err}
	if v.Priority != nil {
		errs = append(errs, v.Priority.Validate())
	}
	if v.ShortTitle != nil {
		errs = append(errs, ValidateIssueShortTitle(*v.ShortTitle))
	}
	for _, ids := range [][]int64{v.Milestones, v.AddMilestones, v.RemoveMilestones} {
		_, err := NormalizeMilestones(ids)
		errs = append(errs, err)
	}
	if v.Milestones != nil && (v.AddMilestones != nil || v.RemoveMilestones != nil) {
		errs = append(errs, workspaceInvalid("conflicting milestone edits", "Replace milestones or add/remove memberships."))
	}
	for _, id := range v.AddMilestones {
		if slices.Contains(v.RemoveMilestones, id) {
			errs = append(errs, workspaceInvalid("conflicting milestone edits", "Add or remove each milestone, not both."))
		}
	}
	if v.Due != nil {
		errs = append(errs, issueDue(*v.Due))
	}
	return errors.Join(errs...)
}

// ApplyWorkspace replaces labels and memberships; empty sets clear them.
// Omitted or null inputs preserve the current value.
func (v IssuePatch) ApplyWorkspace(issue Issue) (Issue, error) {
	if err := v.validateWorkspace(); err != nil {
		return issue, err
	}
	if err := v.checkVerificationChange(issue); err != nil {
		return issue, err
	}
	issue, err := v.applyCode(issue)
	if err != nil {
		return issue, err
	}
	issue = v.applyFields(issue)
	if v.Labels != nil {
		issue.Labels = v.Labels
	}
	if v.Milestones != nil {
		issue.Milestones = slices.Clone(v.Milestones)
	}
	issue.Milestones = append(slices.Clone(issue.Milestones), v.AddMilestones...)
	issue.Milestones = slices.DeleteFunc(issue.Milestones, func(id int64) bool { return slices.Contains(v.RemoveMilestones, id) })
	if v.Due != nil {
		if issue.Kind != IssueMilestone {
			return issue, workspaceInvalid("due requires a milestone", "Set due only on milestones.")
		}
		issue.Due = *v.Due
	}
	return issue.NormalizeWorkspace()
}

func (v IssuePatch) checkVerificationChange(issue Issue) error {
	relinks := v.Repo != nil || v.Branch != nil || v.Upstream != nil
	if relinks && issue.VerificationLinkPinned() {
		return publicerr.New(publicerr.InvalidTransition, "Live verification pins the code link.", "Omit repo, branch and upstream to keep the original link.", nil)
	}
	if issue.VerifyLive && v.VerifyLive != nil && !*v.VerifyLive {
		return publicerr.New(publicerr.InvalidTransition, "Live verification cannot be removed.", "Omit verify_live to preserve the check across reopening.", nil)
	}
	if relinks && issue.AwaitingVerification != nil {
		return issue.CheckManualClosure()
	}
	return nil
}

func (v IssuePatch) applyFields(issue Issue) Issue {
	if v.VerifyLive != nil {
		issue.VerifyLive = *v.VerifyLive
	}
	if v.Priority != nil {
		issue.Priority = *v.Priority
	}
	if v.ShortTitle != nil {
		issue.ShortTitle = *v.ShortTitle
	}
	if v.Owner != nil {
		issue.Owner = *v.Owner
	}
	return issue
}

// applyCode changes the repository and branch of a manual issue only, and
// lets no upstream move leave an issue's repository behind.
func (v IssuePatch) applyCode(issue Issue) (Issue, error) {
	if issue.Kind != IssueManual && (v.Repo != nil || v.Branch != nil) {
		problem := publicerr.New(publicerr.InvalidInput, "code requires a manual issue", "Change code associations only on manual issues.", nil)
		problem.Detail = "Use issue_update repo and branch on a manual issue; CI code follows its run and milestones group issues."
		return issue, problem
	}
	if v.Upstream != nil {
		issue.Upstream = *v.Upstream
	}
	if v.Repo != nil {
		if issue.Repo != *v.Repo {
			issue.ReleasedIn = ""
		}
		issue.Repo = *v.Repo
	}
	if v.Branch != nil {
		if strings.TrimPrefix(issue.Branch, "refs/heads/") != strings.TrimPrefix(*v.Branch, "refs/heads/") {
			issue.ReleasedIn = ""
		}
		issue.Branch = *v.Branch
	}
	if v.Upstream != nil && issue.outsideUpstream() {
		return issue, issue.codeInvalid(repoOutsideUpstream, "Choose a repository in the issue upstream.")
	}
	return issue, nil
}

const repoOutsideUpstream = "repo is outside the issue upstream"

func (v Issue) outsideUpstream() bool {
	return v.Repo != "" && strings.SplitN(v.Repo, "/", 2)[0] != v.Upstream
}

func (v Issue) NormalizeWorkspace() (Issue, error) {
	v, errs := v.normalizeCode()
	return v.normalizeMetadata(errs)
}

func (v Issue) normalizeMetadata(errs []error) (Issue, error) {
	if v.VerifyLive && v.Kind != IssueManual {
		errs = append(errs, workspaceInvalid("verification needs a manual issue", "Set verify_live only on a manual issue."))
	}
	v.Priority = v.Priority.Default()
	errs = append(errs, v.Priority.Validate())
	var err error
	v.Labels, err = NormalizeIssueLabels(v.Labels)
	errs = append(errs, err, issueDue(v.Due), ValidateIssueShortTitle(v.ShortTitle))
	v.Milestones, err = NormalizeMilestones(v.Milestones)
	errs = append(errs, err)
	if v.Kind == IssueMilestone && len(v.Milestones) > 1 {
		errs = append(errs, workspaceInvalid("milestone has multiple parents", "Choose at most one parent milestone."))
	}
	if v.Due != "" && v.Kind != IssueMilestone {
		errs = append(errs, workspaceInvalid("due requires a milestone", "Set due only on milestones."))
	}
	if v.Kind == IssueMilestone && v.Repo != "" {
		errs = append(errs, workspaceInvalid("milestones belong to an upstream", "Omit the repository on a milestone."))
	}
	return v, errors.Join(errs...)
}

// normalizeCode qualifies the branch and requires its repository. A manual
// issue's repository lies inside its upstream on every write; a CI issue's
// pair comes from its run and is checked when its upstream moves.
func (v Issue) normalizeCode() (Issue, []error) {
	var errs []error
	if v.Branch != "" {
		v.Branch = IssueCodeRef(v.Branch)
		if v.Repo == "" || !strings.HasPrefix(v.Branch, "refs/heads/") {
			errs = append(errs, v.codeInvalid("invalid issue branch", "Choose a branch in the issue repository."))
		}
	}
	if v.Kind == IssueManual && v.outsideUpstream() {
		errs = append(errs, v.codeInvalid(repoOutsideUpstream, "Choose a repository in the issue upstream."))
	}
	return v, errs
}

func (v Issue) codeInvalid(reason, remedy string) error {
	problem := publicerr.New(publicerr.InvalidInput, reason, remedy, nil)
	problem.Detail = v.CodeNext()
	return problem
}

// CodeNext names the call that gives this issue a valid repository and branch.
func (v Issue) CodeNext() string {
	switch {
	case v.ID == 0:
		return "Next: issue_create with repo and branch; the repository sets the upstream."
	case v.Kind != IssueManual:
		return fmt.Sprintf("Next: issue_get {\"id\":%d}; its repository and upstream follow its run.", v.ID)
	}
	return fmt.Sprintf("Next: issue_update {\"id\":%d,\"expected_revision\":%d,\"repo\":\"<repository in %s>\",\"branch\":\"<branch>\"}", v.ID, v.Revision, v.Upstream)
}

// ValidateMilestoneLink checks a candidate against records read in one transaction.
func (v Issue) ValidateMilestoneLink(parent Issue, hasMilestones bool) error {
	switch {
	case parent.Kind != IssueMilestone:
		return workspaceInvalid("target is not a milestone", "Choose an issue of kind milestone.")
	case v.ID == parent.ID:
		return workspaceInvalid("milestone cannot link to itself", "Choose a different milestone.")
	case slices.Contains(parent.Milestones, v.ID):
		return workspaceInvalid("milestone cycle", "Remove the existing parent link first.")
	case v.Kind == IssueMilestone && (len(parent.Milestones) > 0 || hasMilestones):
		return workspaceInvalid("milestones nest one level deep", "Use a root milestone as the parent.")
	case !slices.Contains([]string{"", "global", v.Upstream}, parent.Upstream):
		return workspaceInvalid("milestone scope mismatch", "Choose the same upstream or global.")
	}
	return nil
}

// ChangesMilestone reports whether an edit changes the graph's link or scope.
func (v IssuePatch) ChangesMilestone(issue Issue) bool {
	next, err := v.ApplyWorkspace(issue)
	return err != nil || !slices.Equal(next.Milestones, issue.Milestones) || next.Upstream != issue.Upstream
}

// IncludesKind keeps milestones out of ordinary issue lists and counts.
func (v IssueFilter) IncludesKind(kind IssueKind) bool {
	return v.Kind == "" && (v.IncludeMilestones || kind != IssueMilestone) || v.Kind == kind
}

// NormalizeMilestones returns a stable set for replacement and atomic edits.
func NormalizeMilestones(ids []int64) ([]int64, error) {
	if len(ids) > 4096 {
		return nil, workspaceInvalid("too many milestones", "Use at most 4096 milestone IDs.")
	}
	out := slices.Clone(ids)
	for _, id := range out {
		if id <= 0 {
			return nil, workspaceInvalid("invalid milestone ID", "Use positive milestone IDs.")
		}
	}
	slices.Sort(out)
	if len(out) == 0 {
		return nil, nil
	}
	return slices.Compact(out), nil
}

// AddedMilestones are the links whose targets require write authority.
func (v IssuePatch) AddedMilestones() []int64 {
	return append(slices.Clone(v.Milestones), v.AddMilestones...)
}
