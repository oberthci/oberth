package model

import (
	"cmp"
	"slices"
	"time"
)

// IssueHistory is imported text evidence, never an authority or local audit action.
// Empty Text means the source retained no separate text for that entry.
type IssueHistory struct {
	Kind   string     `json:"kind"`
	At     time.Time  `json:"at"`
	Author string     `json:"author"`
	Text   string     `json:"text,omitempty"`
	State  IssueState `json:"state,omitempty"`
}

// IssueImportSource identifies the immutable imported record set after local edits.
// Digests describe content; they never identify an authenticated caller.
type IssueImportSource struct {
	SetSHA256 string `json:"set_sha256"`
	Count     int    `json:"count"`
}

// IssueImportHeader declares the complete number of issue records in one file.
type IssueImportHeader struct {
	Count int `json:"count"`
}

// IssueImportRecord holds one issue or milestone from a JSON Lines import file.
// The imported issue preserves source attribution and history as text evidence.
type IssueImportRecord struct {
	ID         int64          `json:"id"`
	Upstream   string         `json:"upstream"`
	ShortTitle string         `json:"short_title,omitempty"`
	Title      string         `json:"title"`
	Body       string         `json:"body"`
	State      IssueState     `json:"state"`
	CreatedAt  time.Time      `json:"created_at"`
	UpdatedAt  time.Time      `json:"updated_at"`
	ClosedAt   *time.Time     `json:"closed_at"`
	Author     string         `json:"author"`
	Closer     string         `json:"closer"`
	History    []IssueHistory `json:"history"`
	Kind       IssueKind      `json:"kind"`
	Repo       string         `json:"repo,omitempty"`
	Branch     string         `json:"branch,omitempty"`

	Occurrences int64 `json:"occurrences"`
	// Omitted fields keep the semantic digest of earlier import files unchanged.
	VerifyLive     bool          `json:"verify_live,omitempty"`
	Priority       IssuePriority `json:"priority,omitempty"`
	Labels         []string      `json:"labels,omitempty"`
	Milestones     []int64       `json:"milestones,omitempty"`
	Due            string        `json:"due,omitempty"`
	Global         bool          `json:"global,omitempty"`
	ReopenedAt     *time.Time    `json:"reopened_at,omitempty"`
	SourceClosedAt *time.Time    `json:"source_closed_at,omitempty"`
}

func (v IssueImportRecord) Issue(source IssueImportSource) Issue {
	return Issue{VerifyLive: v.VerifyLive, Priority: v.Priority.Default(), Labels: slices.Clone(v.Labels), Milestones: slices.Clone(v.Milestones), Due: v.Due,
		ID: v.ID, Revision: 1, Upstream: v.Upstream, Title: v.Title, ShortTitle: v.ShortTitle, Body: v.Body,
		State: v.State, CreatedAt: v.CreatedAt, UpdatedAt: v.UpdatedAt, ClosedAt: copyPointer(v.ClosedAt),
		ReopenedAt: copyPointer(v.ReopenedAt), SourceClosedAt: copyPointer(cmp.Or(v.SourceClosedAt, v.ClosedAt)),
		Author: v.Author, Closer: v.Closer, History: slices.Clone(v.History), Imported: &source,
		Kind: v.Kind, Repo: v.Repo, Branch: v.Branch, Occurrences: v.Occurrences}
}

// ExportRecord keeps source text and attribution. A CI observation becomes a
// manual copy so that new runs cannot overwrite the recovered record.
func (v Issue) ExportRecord() IssueImportRecord {
	kind := v.Kind
	if kind == IssueCI {
		kind = IssueManual
	}
	closer := v.Closer
	if closer == "" {
		closer = v.ClosedBy
	}
	return IssueImportRecord{
		VerifyLive: v.VerifyLive,
		ID:         v.ID, Upstream: v.Upstream, Global: v.Upstream == "" || v.Upstream == "global", Title: v.Title, ShortTitle: v.ShortTitle, Body: v.Body, State: v.State,
		CreatedAt: v.CreatedAt, UpdatedAt: v.UpdatedAt, ClosedAt: copyPointer(v.ClosedAt),
		ReopenedAt: copyPointer(v.ReopenedAt), SourceClosedAt: copyPointer(cmp.Or(v.SourceClosedAt, v.ClosedAt)),
		Author: v.Author, Closer: closer, History: slices.Clone(v.History), Kind: kind, Repo: v.Repo, Branch: v.Branch, Occurrences: v.Occurrences,
		Priority: v.Priority, Labels: slices.Clone(v.Labels), Milestones: slices.Clone(v.Milestones), Due: v.Due,
	}
}

// CheckWorkspace validates metadata without rewriting source branch spelling.
func (v IssueImportRecord) CheckWorkspace() error {
	issue, err := v.Issue(IssueImportSource{}).normalizeMetadata(nil)
	if err != nil {
		return err
	}
	if !slices.Equal(issue.Labels, v.Labels) || !slices.Equal(issue.Milestones, v.Milestones) {
		return workspaceInvalid("invalid import metadata", "Use sorted unique milestone numbers and normalized labels.")
	}
	return nil
}

// Defaults supplies omitted display metadata; explicitly supplied timestamps survive.
func (v *IssueImportRecord) Defaults() {
	if v.Kind == "" {
		v.Kind = IssueManual
	}
	if v.Occurrences == 0 {
		v.Occurrences = 1
	}
	if len(v.History) == 0 {
		v.History = nil
	}
	if !v.UpdatedAt.IsZero() {
		return
	}
	v.UpdatedAt = v.CreatedAt
	for _, at := range []*time.Time{v.ClosedAt, v.ReopenedAt, v.SourceClosedAt} {
		if at != nil && at.After(v.UpdatedAt) {
			v.UpdatedAt = *at
		}
	}
	for _, h := range v.History {
		if h.At.After(v.UpdatedAt) {
			v.UpdatedAt = h.At
		}
	}
}
