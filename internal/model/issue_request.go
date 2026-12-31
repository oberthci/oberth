package model

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"strings"

	"github.com/oberthci/oberth/internal/publicerr"
)

// IssuePatch is the issue_update input. Nil selectors mean omitted, including
// explicit JSON null. A supplied revision must be positive for durable CAS.
// Upstream pointing to empty or global requests an installation-wide issue;
// the service checks authority for that move before changing durable state.
type IssuePatch struct {
	VerifyLive   *bool          `json:"verify_live,omitempty"`
	Verification string         `json:"-"`
	Priority     *IssuePriority `json:"priority,omitempty"`

	Repo               *string  `json:"repo,omitempty"`
	Branch             *string  `json:"branch,omitempty"`
	Labels             []string `json:"labels,omitempty"`
	Milestones         []int64  `json:"milestones,omitempty"`
	AddMilestones      []int64  `json:"add_milestones,omitempty"`
	RemoveMilestones   []int64  `json:"remove_milestones,omitempty"`
	Due                *string  `json:"due,omitempty"`
	ID                 int64    `json:"id"`
	ExpectedRevision   *int64   `json:"expected_revision,omitempty"`
	ExpectedBodySHA256 string   `json:"expected_body_sha256,omitempty"`
	ShortTitle         *string  `json:"short_title,omitempty"`
	Title              *string  `json:"title,omitempty"`
	Body               *string  `json:"body,omitempty"`

	Owner    *string `json:"owner,omitempty"`
	Upstream *string `json:"upstream,omitempty"`
}

// Matches checks both supplied preconditions against the same stored revision.
func (v IssuePatch) Matches(issue Issue) bool {
	if v.ExpectedRevision != nil && *v.ExpectedRevision != issue.Revision {
		return false
	}
	if v.ExpectedBodySHA256 == "" {
		return true
	}
	digest := sha256.Sum256([]byte(issue.Body))
	return strings.EqualFold(v.ExpectedBodySHA256, hex.EncodeToString(digest[:]))
}

func (v IssuePatch) Clone() IssuePatch {
	v.VerifyLive = copyPointer(v.VerifyLive)
	v.ExpectedRevision = copyPointer(v.ExpectedRevision)
	v.Repo = copyPointer(v.Repo)
	v.Branch = copyPointer(v.Branch)
	v.Title = copyPointer(v.Title)
	v.Owner = copyPointer(v.Owner)
	v.ShortTitle = copyPointer(v.ShortTitle)
	v.Body = copyPointer(v.Body)
	v.Upstream = copyPointer(v.Upstream)
	v.Labels = slices.Clone(v.Labels)
	v.Milestones = slices.Clone(v.Milestones)
	v.AddMilestones = slices.Clone(v.AddMilestones)
	v.RemoveMilestones = slices.Clone(v.RemoveMilestones)
	v.Due = copyPointer(v.Due)
	v.Priority = copyPointer(v.Priority)
	return v
}

// Validate reports every independently knowable ID, revision and work-state
// refusal. Body-hash comparison and authorization belong to the durable action.
func (v IssuePatch) Validate() error {
	errs := []error{v.validateWorkspace()}
	if v.ID <= 0 {
		errs = append(errs, publicerr.New(publicerr.InvalidInput, "invalid issue ID", "supply a positive issue ID", nil))
	}
	if v.ExpectedRevision != nil && *v.ExpectedRevision <= 0 {
		errs = append(errs, publicerr.New(publicerr.InvalidInput, "invalid expected revision", "supply a positive expected_revision or omit it", nil))
	}
	err := errors.Join(errs...)
	if err == nil {
		return nil
	}
	return publicerr.Classify(err)
}

// IssueFilter selects one page within the actor's scope. View selects a
// derived issue list. Before and After are issue IDs that anchor the page
// in the selected order. Empty selectors and zero limits use service defaults.
type IssueFilter struct {
	AwaitingVerification bool `json:"awaiting_verification,omitempty"`

	IncludeMilestones  bool   `json:"-"` // Include the bands and their members in one timeline snapshot.
	MatchingMilestones bool   `json:"-"`
	MilestoneState     string `json:"milestone_state,omitempty"`
	MilestoneQuery     string `json:"milestone_query,omitempty"`
	MilestoneLimit     int    `json:"milestone_limit,omitempty"`
	MilestoneBefore    int64  `json:"milestone_before,omitempty"`
	MilestoneAfter     int64  `json:"milestone_after,omitempty"`

	Priority           string   `json:"priority,omitempty"`
	Milestones         []int64  `json:"milestones,omitempty"`
	View               string   `json:"view,omitempty"`
	Workspace          bool     `json:"-"`
	WorkspaceMilestone int64    `json:"-"`
	Unassigned         bool     `json:"-"`
	Milestone          int64    `json:"milestone,omitempty"`
	Label              string   `json:"-"`
	Labels             []string `json:"label,omitempty"`
	Owner              string   `json:"owner,omitempty"`
	Agent              string   `json:"agent,omitempty"`
	Repo               string   `json:"repo,omitempty"`

	Kind   IssueKind `json:"kind,omitempty"`
	State  string    `json:"state,omitempty"`
	Query  string    `json:"query,omitempty"`
	Before int64     `json:"before,omitempty"`
	After  int64     `json:"after,omitempty"`
	Limit  int       `json:"limit,omitempty"`

	WebPriorityDefaults bool `json:"-"`
	// LiveAgents contains authorized live lease labels for this read only.
	LiveAgents map[int64][]string `json:"-"`
}

func (f IssueFilter) MatchesOwner(owner string) bool { return f.Owner == "" || f.Owner == owner }

// MilestoneIDs selects existing scopes; an empty selection means every scope.
func (f IssueFilter) MilestoneIDs() []int64 {
	if len(f.Milestones) > 0 {
		return f.Milestones
	}
	if f.Milestone > 0 {
		return []int64{f.Milestone}
	}
	return nil
}

// ValidMilestones keeps a scope set separate from the single-scope selectors.
func (f IssueFilter) ValidMilestones() bool {
	if f.Milestone < 0 || len(f.Milestones) > 0 && (f.Milestone != 0 || f.Unassigned) {
		return false
	}
	for _, id := range f.Milestones {
		if id < 0 {
			return false
		}
	}
	return true
}
