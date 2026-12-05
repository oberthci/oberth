package model

import (
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/publicerr"
)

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
	if v.Milestone != nil && *v.Milestone < 0 {
		errs = append(errs, workspaceInvalid("invalid milestone ID", "Use a positive ID, or zero to clear."))
	}
	if v.Due != nil {
		errs = append(errs, issueDue(*v.Due))
	}
	return errors.Join(errs...)
}

// ApplyWorkspace replaces labels; zero clears the milestone.
// Omitted or null inputs preserve the current value; an empty label set clears it.
func (v IssuePatch) ApplyWorkspace(issue Issue) (Issue, error) {
	if err := v.validateWorkspace(); err != nil {
		return issue, err
	}
	if issue.Kind != IssueManual && (v.Repo != nil || v.Branch != nil) {
		problem := publicerr.New(publicerr.InvalidInput, "code requires a manual issue", "Change code associations only on manual issues.", nil)
		problem.Detail = "Use issue_update repo and branch on a manual issue; CI code follows its run and milestones group issues."
		return issue, problem
	}
	if v.Repo != nil {
		issue.Repo = *v.Repo
	}
	if v.Branch != nil {
		issue.Branch = *v.Branch
	}
	if v.Labels != nil {
		issue.Labels = v.Labels
	}
	if v.Milestone != nil {
		issue.Milestone = copyPointer(v.Milestone)
		if *v.Milestone == 0 {
			issue.Milestone = nil
		}
	}
	if v.Due != nil {
		if issue.Kind != IssueMilestone {
			return issue, workspaceInvalid("due requires a milestone", "Set due only on milestones.")
		}
		issue.Due = *v.Due
	}
	return issue.NormalizeWorkspace()
}

func (v Issue) NormalizeWorkspace() (Issue, error) {
	var errs []error
	var err error
	if v.Branch != "" {
		if !strings.HasPrefix(v.Branch, "refs/") {
			v.Branch = "refs/heads/" + v.Branch
		}
		if v.Repo == "" || !strings.HasPrefix(v.Branch, "refs/heads/") {
			errs = append(errs, workspaceInvalid("invalid issue branch", "Choose a branch in the issue repository."))
		}
	}
	v.Labels, err = NormalizeIssueLabels(v.Labels)
	errs = append(errs, err, issueDue(v.Due))
	if v.Milestone != nil && *v.Milestone <= 0 {
		errs = append(errs, workspaceInvalid("invalid milestone ID", "Use a positive milestone ID."))
	}
	if v.Due != "" && v.Kind != IssueMilestone {
		errs = append(errs, workspaceInvalid("due requires a milestone", "Set due only on milestones."))
	}
	if v.Kind == IssueMilestone && v.Repo != "" {
		errs = append(errs, workspaceInvalid("milestones belong to an upstream", "Omit the repository on a milestone."))
	}
	return v, errors.Join(errs...)
}

// ValidateMilestoneLink checks a candidate against records read in one transaction.
func (v Issue) ValidateMilestoneLink(parent Issue, hasMilestones bool) error {
	switch {
	case parent.Kind != IssueMilestone:
		return workspaceInvalid("target is not a milestone", "Choose an issue of kind milestone.")
	case v.ID == parent.ID:
		return workspaceInvalid("milestone cannot link to itself", "Choose a different milestone.")
	case parent.Milestone != nil && *parent.Milestone == v.ID:
		return workspaceInvalid("milestone cycle", "Remove the existing parent link first.")
	case v.Kind == IssueMilestone && (parent.Milestone != nil || hasMilestones):
		return workspaceInvalid("milestones nest one level deep", "Use a root milestone as the parent.")
	case !slices.Contains([]string{"", "global", v.Upstream}, parent.Upstream):
		return workspaceInvalid("milestone scope mismatch", "Choose the same upstream or global.")
	}
	return nil
}

// ChangesMilestone reports whether an edit changes the graph's link or scope.
func (v IssuePatch) ChangesMilestone(issue Issue) bool {
	current := int64(0)
	if issue.Milestone != nil {
		current = *issue.Milestone
	}
	return v.Milestone != nil && *v.Milestone != current || v.Upstream != nil && *v.Upstream != issue.Upstream
}

// IncludesKind keeps milestones out of ordinary issue lists and counts.
func (v IssueFilter) IncludesKind(kind IssueKind) bool {
	return v.Kind == "" && kind != IssueMilestone || v.Kind == kind
}
