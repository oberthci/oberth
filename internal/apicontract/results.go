package apicontract

import (
	"time"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

type RunIssue struct {
	ShortTitle string `json:"short_title,omitempty"`
	ID         int64  `json:"id"`
	Title      string `json:"title"`
}

// RunRecord is one run as run_get and run_list return it: the run projection
// and the recorded cause of the run, both visible only inside the caller's scope.
type RunRecord struct {
	Patched bool       `json:"patched,omitempty"`
	Issues  []RunIssue `json:"issues,omitempty"`
	Held    bool       `json:"held,omitempty"`
	// AssistanceHeader is the server-selected display cause; frozen evidence stays separate.
	AssistanceHeader    model.AssistanceExclusion `json:"assistance_header,omitzero"`
	Holds               []model.LiveHold          `json:"holds,omitempty"`
	Advisory            string                    `json:"advisory,omitempty"`
	NextDisplay         string                    `json:"next_display,omitempty"`
	Findings            []Finding                 `json:"findings,omitempty"`
	UnarmedSteps        []model.UnarmedStep       `json:"unarmed_steps,omitempty"`
	AssistanceExclusion model.AssistanceExclusion `json:"assistance_exclusion,omitzero"`
	// HoldCounts is absent when complete counts exceed the evidence budget.
	HoldCounts      *model.HoldCounts  `json:"hold_counts,omitempty"`
	AssistCycles    []AssistCycle      `json:"assist_cycles,omitzero"`
	NextAssistAfter *int64             `json:"next_assist_after,omitempty"`
	LogUsage        *logcontract.Usage `json:"log_usage,omitempty"`
	stepmodel.RunSummary
	model.RunCause
	// SelectedFile is the explicit workflow choice, including refused admissions.
	SelectedFile string `json:"selected_file,omitempty"`
}

type RunPage struct {
	Suggestions stateport.RunListSuggestions `json:"suggestions"`
	Counts      stateport.RunListCounts      `json:"counts"`
	NextAfter   string                       `json:"next_after,omitempty"`
	Total       int                          `json:"total"`
	Offset      int                          `json:"offset"`
	Runs        []RunRecord                  `json:"runs"`
	NextCursor  string                       `json:"next_cursor,omitempty"`
	// ServerTime is the server's clock when it read the page, so a reader ages the runs
	// against the clock that stamped them.
	ServerTime time.Time `json:"server_time,omitzero"`
}
type RunRepositoryCounts struct {
	Repo   string                      `json:"repo"`
	Counts map[stepmodel.RunStatus]int `json:"counts"`
}
type RunCounts struct {
	Views *map[string][]RunRepositoryCounts `json:"views,omitempty"`
	// Total covers the complete authorized selection; legacy counts omit it.
	Total        *int                   `json:"total,omitempty"`
	Repositories *[]RunRepositoryCounts `json:"repositories,omitempty"`
	Held         *int                   `json:"held,omitempty"`
	ServerTime   time.Time              `json:"server_time,omitzero"`
	Queued       int                    `json:"queued"`
	Running      int                    `json:"running"`
	Passed       int                    `json:"passed"`
	Failed       int                    `json:"failed"`
	Cancelled    int                    `json:"cancelled"`
}

// HoldRefusal retains the current refusal for an individually reported hold.
type HoldRefusal struct {
	model.HeldNotice
	Reason string `json:"reason"`
	Detail string `json:"detail,omitempty"`
}

type WaitResult struct {
	HoldEndCursor  int64                 `json:"hold_end_cursor,omitempty"`
	AfterHolds     []string              `json:"after_holds,omitempty"`
	HoldRefusals   []HoldRefusal         `json:"hold_refusals,omitempty"`
	CommitSHA      string                `json:"commit_sha,omitempty"` // Selected commit when no run was recorded before timeout.
	UnarmedSteps   []model.UnarmedStep   `json:"unarmed_steps,omitempty"`
	HoldEnds       []model.HoldEnd       `json:"hold_ends,omitempty"`
	HeldNotices    []model.HeldNotice    `json:"held_notices,omitempty"`
	SnapshotNeeded bool                  `json:"snapshot_needed,omitempty"`
	HoldsDrained   bool                  `json:"holds_drained,omitempty"`
	Run            *stepmodel.RunSummary `json:"run"`
	TimedOut       bool                  `json:"timed_out"`
}
type LogResult struct {
	// Selection is the log owner's resolved selector, kept off the wire.
	Selection     logcontract.Selector `json:"-"`
	Usage         *logcontract.Usage   `json:"usage,omitempty"`
	Containers    []Container          `json:"containers,omitzero"`
	ID            string               `json:"id,omitempty"`
	NodeID        string               `json:"node_id,omitempty"`
	Container     string               `json:"container,omitempty"`
	Content       string               `json:"content"`
	Meta          logcontract.Meta     `json:"meta"`
	DisplayReason string               `json:"display_reason,omitempty"`
	Detail        string               `json:"detail,omitempty"`
}
type Container struct {
	NodeID    string `json:"node_id"`
	PodName   string `json:"pod_name"`
	Container string `json:"container"`
}
type ContainerPage struct {
	Containers []Container `json:"containers"`
}

const InvalidPromotionPolicyWarning = "Invalid .oberth/promotion.yaml. No review gate. Branch CI required."

// PromoteResult identifies the source evidence and the tested result of one promotion.
type PromoteResult struct {
	Warning     string `json:"warning,omitempty"`
	ID          string `json:"id"`
	TestedRunID string `json:"tested_run_id"`
	CommitSHA   string `json:"commit_sha"`
	RunID       string `json:"run_id"`
	State       string `json:"state"`
}

type Receipt struct {
	ID      string `json:"id"`
	State   string `json:"state,omitempty"`
	Warning string `json:"warning,omitempty"`
}
type HoldPage struct {
	Holds               []model.LiveHold `json:"holds"`
	HoldEnds            []model.HoldEnd  `json:"hold_ends,omitempty"`
	HoldEndCursor       int64            `json:"hold_end_cursor"`
	HoldEndsUnavailable bool             `json:"hold_ends_unavailable,omitempty"`
}
type ExecResult struct {
	OtherOpenHolds string `json:"other_open_holds,omitempty"`
	Stdout         string `json:"stdout"`
	Stderr         string `json:"stderr"`
	Remedy         string `json:"remedy,omitempty"`
	ExitCode       int    `json:"exit_code"`
	Truncated      bool   `json:"truncated"`
}
type Finding struct {
	Advisory bool   `json:"advisory,omitempty"`
	Command  string `json:"command,omitempty"`
	Path     string `json:"path"`
	Code     string `json:"code"`
	Reason   string `json:"reason"`
	Remedy   string `json:"remedy"`
	Detail   string `json:"detail,omitempty"`
}
type Check struct {
	Name   string `json:"name"`
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
}
type RunCheckResult struct {
	// ReleaseTag is set only after checking this proposed tag's release route and
	// live grant authority at CommitSHA; ordinary inspection leaves it empty.
	ReleaseTag   string                  `json:"release_tag,omitempty"`
	OK           bool                    `json:"ok"`
	Repo         string                  `json:"repo"`
	Ref          string                  `json:"ref"`
	ObjectSHA    *string                 `json:"object_sha"`
	CommitSHA    *string                 `json:"commit_sha"`
	SelectedFile *string                 `json:"selected_file"`
	SpecDigest   *string                 `json:"spec_digest"`
	Plan         *admissioncontract.Plan `json:"plan"`
	Findings     []Finding               `json:"findings"`
	Checks       []Check                 `json:"checks"`
}
type PromotionPage struct {
	Promotions []model.Promotion `json:"promotions"`
	NextCursor string            `json:"next_cursor,omitempty"`
}
type Grant struct {
	// Presence contains account names and present/missing/unknown facts for administrators.
	// Unknown checks include a public reason of at most 40 characters.
	Presence          []Check `json:"presence,omitempty"`
	DefaultBranchOnly bool    `json:"default_branch_only,omitempty"`
	ID                string  `json:"id"`
	Repo              string  `json:"repo"`
	File              string  `json:"file"`
	Step              string  `json:"step"`
	Path              string  `json:"path"`
	Status            string  `json:"status"`
	// Warning names follow-up work a saved grant change did not finish.
	Warning string `json:"warning,omitempty"`
}
type GrantPage struct {
	Grants []Grant `json:"grants"`
}

type IssueMilestone = model.MilestoneProgress
type IssueWorkspace = model.IssueWorkspace

// IssueMilestoneRow carries panel progress and the count under the issue filters.
type IssueMilestoneRow struct {
	ID         int64            `json:"id"`
	Title      string           `json:"title"`
	ShortTitle string           `json:"short_title"`
	Parent     *int64           `json:"parent"`
	State      model.IssueState `json:"state"`
	Due        string           `json:"due"`
	model.IssueMilestoneCount
}

// IssuePage uses the selected view order. Counts remove each facet's filter.
// Offset is the number of matching rows ahead of this page.
type IssuePage struct {
	Milestones          *[]IssueMilestoneRow   `json:"milestones,omitempty"`
	MilestonesOffset    *int                   `json:"milestones_offset,omitempty"`
	MilestonesTotal     *int                   `json:"milestones_total,omitempty"`
	MilestonesOmitted   *int                   `json:"milestones_omitted,omitempty"`
	MilestoneNextBefore int64                  `json:"milestone_next_before,omitempty"`
	MilestoneNextAfter  int64                  `json:"milestone_next_after,omitempty"`
	UnassignedCount     *int                   `json:"unassigned_count,omitempty"`
	Suggestions         model.IssueSuggestions `json:"suggestions"`
	Agents              *model.AgentsOnline    `json:"agents,omitempty"`
	Issues              []model.Issue          `json:"issues"`
	Counts              model.IssueCounts      `json:"counts"`
	Total               int                    `json:"total"`
	Offset              int                    `json:"offset"`
	NextBefore          int64                  `json:"next_before,omitempty"`
	NextAfter           int64                  `json:"next_after,omitempty"`
	Workspace           *IssueWorkspace        `json:"-"`

	PrioritySelection *model.IssuePrioritySelection `json:"priority_selection,omitempty" schema:"-"`
}

type IssueResult struct {
	State         model.IssueState `json:"state,omitempty"`
	UpdatedAt     *time.Time       `json:"updated_at,omitempty"`
	Occurrences   int64            `json:"occurrences,omitempty"`
	AppendedBytes int              `json:"appended_bytes,omitempty"`
	ID            int64            `json:"id"`
	Issue         *model.Issue     `json:"issue,omitempty"`
	Error         *publicerr.Error `json:"error,omitempty"`
	Deleted       bool             `json:"deleted,omitempty"`
}
type IssueManyResult struct {
	Issues []IssueResult `json:"issues"`
}
type RepositoryIdentity struct {
	DisplayReason string `json:"display_reason,omitempty"`
	Source        string `json:"source"`
	Fingerprint   string `json:"fingerprint"`
	PublicKey     string `json:"public_key,omitempty"`
	Remedy        string `json:"remedy,omitempty"`
}

type Repository struct {
	// DisplayReason is a whole phrase of at most 40 characters.
	DisplayReason string                `json:"display_reason,omitempty"`
	SSHIdentity   *RepositoryIdentity   `json:"ssh_identity,omitempty"`
	Repo          string                `json:"repo"`
	DefaultBranch string                `json:"default_branch"`
	Archived      bool                  `json:"archived"`
	BranchCount   *int                  `json:"branch_count"`
	LatestRun     *stepmodel.RunSummary `json:"latest_run"`
	RecentRuns    []stateport.RunMark   `json:"recent_runs,omitzero"`
}
type RepoPage struct {
	Upstreams    []Upstream   `json:"upstreams,omitempty"`
	Repositories []Repository `json:"repositories"`
}
type Identity struct {
	ExpiresAt   *time.Time `json:"expires_at,omitempty"`
	Identity    string     `json:"identity"`
	Fingerprint string     `json:"fingerprint"`
	Admin       bool       `json:"admin"`
	Scope       []string   `json:"scope"`
	PublicKey   string     `json:"public_key,omitempty"`
	Certificate string     `json:"certificate,omitempty"`
}
type IdentityPage struct {
	Uplinks []Uplink `json:"uplinks"`
}
type Upstream struct {
	DisplayReason string   `json:"display_reason,omitempty"`
	Context       []string `json:"context,omitempty"`
	Remedy        string   `json:"remedy,omitempty"`
	Offered       []string `json:"offered,omitempty"`
	Replaced      []string `json:"replaced,omitempty"`
	Name          string   `json:"name"`
	BaseURL       string   `json:"base_url"`
	Org           string   `json:"org"`
	PublicKey     string   `json:"public_key,omitempty"`
	Fingerprint   string   `json:"fingerprint,omitempty"`
	Pending       *bool    `json:"pending,omitempty"`
}
type UpstreamKeyResult struct {
	Scope       string     `json:"scope"`
	PublicKey   string     `json:"public_key"`
	Fingerprint string     `json:"fingerprint"`
	Upstreams   []Upstream `json:"upstreams"`
}
type UpstreamPage struct {
	Upstreams []Upstream `json:"upstreams"`
}
type AuditRecord struct {
	model.AuditAction
	SHA256         string `json:"sha256"`
	PreviousSHA256 string `json:"previous_sha256"`
}
type AuditPage struct {
	Records    []AuditRecord `json:"records"`
	NextCursor string        `json:"next_cursor,omitempty"`
}
type Schedule struct {
	Repo          string `json:"repo"`
	Entry         string `json:"entry"`
	Paused        bool   `json:"paused"`
	DisplayReason string `json:"display_reason"`
	Detail        string `json:"detail,omitempty"`
}
type SchedulePage struct {
	Schedules []Schedule `json:"schedules"`
}
type PartStatus struct {
	Remedy        string `json:"remedy,omitempty"`
	Name          string `json:"name"`
	Ready         bool   `json:"ready"`
	DisplayReason string `json:"display_reason"`
}

type EffectiveSetting struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Source string `json:"source"`
}

type SystemStatus struct {
	LogStorage    *logcontract.StoragePreview `json:"log_storage,omitempty"`
	Settings      *[]EffectiveSetting         `json:"settings,omitempty"`
	SchemaVersion int                         `json:"schema_version,omitempty"`
	Protocol      stateport.Protocol          `json:"protocol,omitzero"`
	Parts         []PartStatus                `json:"parts"`
	Ready         bool                        `json:"ready"`
	Version       string                      `json:"version"`
	DisplayReason string                      `json:"display_reason"`
	Detail        string                      `json:"detail,omitempty"`
}
type EventResult struct {
	model.EventPage
	OpenHolds []model.AgentEvent `json:"open_holds,omitempty"`
	TimedOut  bool               `json:"timed_out"`
	// OpenHoldDeliveries carries native identity only as far as the answer writer.
	OpenHoldDeliveries []model.HeldNotice `json:"-"`
}
type Uplink struct {
	Identity    string     `json:"identity"`
	Fingerprint string     `json:"fingerprint"`
	Admin       bool       `json:"admin"`
	Scope       []string   `json:"scope"`
	CreatedAt   time.Time  `json:"created_at,omitzero"`
	LastSeen    *time.Time `json:"last_seen"`
	RevokedAt   *time.Time `json:"revoked_at"`
	ExpiresAt   *time.Time `json:"expires_at"`
	NoExpiry    bool       `json:"no_expiry"`
	Pending     bool       `json:"pending"`
}
type PublicIdentity struct {
	Fingerprint string `json:"fingerprint,omitempty"`
	Name        string `json:"name"`
	PublicKey   string `json:"public_key,omitempty"`
	Certificate string `json:"certificate,omitempty"`
}

// PromotionWaitResult separates observation timeout from durable promotion state.
// A passed promotion carries the publication of its target branch.
type PromotionWaitResult struct {
	SnapshotNeeded bool               `json:"snapshot_needed,omitempty"`
	Promotion      *model.Promotion   `json:"promotion,omitempty"`
	Publication    *model.Publication `json:"publication,omitempty"`
	TimedOut       bool               `json:"timed_out"`
}
type PublicationPage struct {
	Publications []model.Publication `json:"publications"`
	NextCursor   string              `json:"next_cursor,omitempty"`
}

func (v *WaitResult) waitTimedOut() { v.TimedOut = true }
func (v *EventResult) waitTimedOut() {
	v.TimedOut = true
	if v.Events == nil {
		v.Events = []model.AgentEvent{}
	}
}
func (v *PromotionWaitResult) waitTimedOut() { v.TimedOut = true }

type Capability struct {
	Namespace      string         `json:"namespace" required:"true"`
	ServiceAccount string         `json:"service_account" required:"true"`
	ResourceKinds  []ResourceKind `json:"resource_kinds,omitempty"`
	// Warning names follow-up work a saved grant did not finish; never stored.
	Warning string `json:"warning,omitempty"`
}
type ResourceKind struct {
	APIVersion string   `json:"api_version" required:"true"`
	Kind       string   `json:"kind" required:"true"`
	Actions    []string `json:"actions" required:"true"`
}

// HasHoldNotice includes both offered and ended hold facts.
func (r WaitResult) HasHoldNotice() bool { return len(r.HeldNotices) > 0 || len(r.HoldEnds) > 0 }
