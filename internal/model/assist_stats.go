package model

import "time"

// AssistStats describes a bounded cohort of runs, selected by recorded start.
// CoveredThrough and CoveredSequence identify the last fully loaded run in
// SQLite millisecond start/sequence descending order, not a collection watermark.
type AssistStats struct {
	Holds               []AssistStatsHold      `json:"holds,omitempty"`
	Definitions         []AssistStatDefinition `json:"definitions,omitzero"`
	RunID               string                 `json:"run_id,omitempty"`
	ExcludePlanted      bool                   `json:"exclude_planted"`
	RedToGreen          RedToGreenStats        `json:"red_to_green"`
	RepairedRuns        []RepairedRunStats     `json:"repaired_runs,omitzero"`
	Since               time.Time              `json:"since"`
	Until               time.Time              `json:"until"`
	RowCap              int                    `json:"row_cap"`
	PartialReason       string                 `json:"partial_reason"`
	CoveredSequence     int64                  `json:"covered_sequence"`
	Partial             bool                   `json:"partial"`
	CoveredThrough      *time.Time             `json:"covered_through"`
	ParticipantsSince   *time.Time             `json:"participants_since"`
	ParticipantsPartial bool                   `json:"participants_partial"`
	RefusalsSince       *time.Time             `json:"refusals_since"`
	Claims              *ClaimStats            `json:"claims"`
	Totals              AssistStatsCounts      `json:"totals"`
	Repositories        []AssistRepoStats      `json:"repositories,omitzero"`
}

// RedToGreenStats uses elapsed minutes across closed episodes.
type RedToGreenStats struct {
	Open          int             `json:"open_episodes"`
	WithResume    RedToGreenGroup `json:"with_passing_resume"`
	WithoutResume RedToGreenGroup `json:"without_passing_resume"`
	All           RedToGreenGroup `json:"all"`
}

type RedToGreenGroup struct {
	Episodes      int      `json:"episodes"`
	MedianMinutes *float64 `json:"median_minutes"`
}

// RepairedRunStats reports observations about one run with a passing resume.
// RebuildsAvoided is unknown because a rebuild that did not happen leaves no record.
type RepairedRunStats struct {
	RunID              string `json:"run_id"`
	NextCleanRunID     string `json:"next_clean_run_id,omitempty"`
	NextCleanRunPassed *bool  `json:"next_clean_run_passed"`
	RebuildsAvoided    *int   `json:"rebuilds_avoided"`
}

// AssistStatsHold is a generation's recorded facts for a selected run.
type AssistStatsHold struct {
	Step         string                  `json:"step"`
	NodeID       string                  `json:"node_id"`
	Generation   int64                   `json:"hold_generation"`
	HeldSince    time.Time               `json:"held_since,omitzero"`
	OpenedAt     time.Time               `json:"opened_at,omitzero"`
	FirstClaimAt time.Time               `json:"first_claim_at,omitzero"`
	Planted      bool                    `json:"planted"`
	Outcome      string                  `json:"outcome"`
	Cause        string                  `json:"cause"`
	Actions      []AssistStatsHoldAction `json:"actions"`
}

type AssistStatsHoldAction struct {
	Action     string    `json:"action"`
	At         time.Time `json:"at"`
	Agent      string    `json:"agent,omitempty"`
	ClientName string    `json:"client_name,omitempty"`
	Delivery   string    `json:"delivery,omitempty"`
	Refused    bool      `json:"refused,omitempty"`
}

type AssistStatDefinition struct {
	Metric  string `json:"metric"`
	Unit    string `json:"unit"`
	Meaning string `json:"meaning"`
}

type AssistRepoStats struct {
	Repo string `json:"repo"`
	AssistStatsCounts
}

// AssistRunContribution is one positive contributor to its enclosing total.
type AssistRunContribution struct {
	ID           string  `json:"id"`
	Repo         string  `json:"repo"`
	Count        int     `json:"count"`
	SharePercent float64 `json:"share_percent"`
}

type AssistReasonCount struct {
	Reason string `json:"reason"`
	Count  int    `json:"count"`
}

// Nil durations mean unknown; zero is reserved for a measured zero duration.
// UnrecordedHoldReasons partitions FailedStepsWithoutRecordedHold using saved
// evidence, without claiming an offer was refused.
type AssistStatsCounts struct {
	// Activity medians include zero counts for every fully loaded assisted run.
	WindowRunCount           int      `json:"window_run_count"`
	PlantedHoldsExcluded     int      `json:"planted_holds_excluded"`
	RunCount                 int      `json:"run_count"`
	MedianExecSessionsPerRun *float64 `json:"median_exec_sessions_per_run"`
	MedianHoldsOfferedPerRun *float64 `json:"median_holds_offered_per_run"`
	MedianResumesPerRun      *float64 `json:"median_resumes_per_run"`
	// Top lists contain at most five positive contributors, ordered by count,
	// then repository and run ID. Shares use this enclosing cohort's totals.
	TopExecRuns []AssistRunContribution `json:"top_exec_runs"`
	TopHoldRuns []AssistRunContribution `json:"top_hold_runs"`
	// SkewNote is nonempty when one run exceeds 25% of execs, holds or resumes.
	SkewNote string `json:"skew_note"`

	AssistedFailedRuns         int                 `json:"assisted_failed_runs"`
	HoldClaims                 int                 `json:"hold_claims"`
	HoldsEndedOverExpected     int                 `json:"holds_ended_over_expected"`
	HoldsWithExecPatchOrResume int                 `json:"holds_with_exec_patch_or_resume"`
	HoldsWithPatchOrResume     int                 `json:"holds_with_patch_or_resume"`
	HoldsOnlyOpened            int                 `json:"holds_only_opened"`
	OutcomeCauses              []AssistReasonCount `json:"outcome_causes"`
	ExpiredHoldReasons         []AssistReasonCount `json:"expired_hold_reasons"`
	// HoldsOpened counts holds with a claim, look, exec or resume.
	HoldsOpened          int                 `json:"holds_opened" desc:"Holds with a claim, look, exec or resume."`
	HoldsNotOpenedTold   int                 `json:"holds_not_opened_told"`
	HoldsNotOpenedUntold int                 `json:"holds_not_opened_untold"`
	HoldsNotOpened       int                 `json:"holds_not_opened"`
	NotOpenedReasons     []AssistReasonCount `json:"not_opened_reasons"`
	// SupersededWhileHeld is the explicitly attributed subset of cancellations.
	SupersededWhileHeld            int                 `json:"superseded_while_held"`
	CancelledWhileHeld             int                 `json:"cancelled_while_held"`
	HoldsResumed                   int                 `json:"holds_resumed"`
	HoldsFailed                    int                 `json:"holds_failed"`
	PassesWithNewPatch             int                 `json:"passes_with_new_patch"`
	PassesWithUnchangedPatch       int                 `json:"passes_with_unchanged_patch"`
	PassesWithoutPatch             int                 `json:"passes_without_patch"`
	HoldsPassed                    int                 `json:"holds_passed"`
	MinutesNotRepeated             *float64            `json:"minutes_not_repeated"`
	MinutesNotRepeatedSamples      int                 `json:"minutes_not_repeated_samples"`
	MinutesNotRepeatedUnknown      int                 `json:"minutes_not_repeated_unknown"`
	HoldsOffered                   int                 `json:"holds_offered"`
	FailedStepsWithoutRecordedHold int                 `json:"failed_steps_without_recorded_hold"`
	UnrecordedHoldReasons          []AssistReasonCount `json:"unrecorded_hold_reasons"`
	HoldsNotOffered                int                 `json:"holds_not_offered"`
	NotOfferedReasons              []AssistReasonCount `json:"not_offered_reasons"`
	ExecSessions                   int                 `json:"exec_sessions"`
	ResumesByFromStep              map[string]int      `json:"resumes_by_from_step,omitempty"`
	Resumes                        int                 `json:"resumes"`
	ResumedPassedRuns              int                 `json:"resumed_passed_runs"`
	ResumedFailedRuns              int                 `json:"resumed_failed_runs"`
	ResumedUnknownRuns             int                 `json:"resumed_unknown_runs"`
	PatchesCaptured                int                 `json:"patches_captured"`
	ReleasedHolds                  int                 `json:"released_holds"`
	ReleaseReasons                 []AssistReasonCount `json:"release_reasons"`
	ExpiredHolds                   int                 `json:"expired_holds"`
	RefusalCount                   int                 `json:"refusal_count"`
	Refusals                       []AssistReasonCount `json:"refusals"`
	HoldToResumeSeconds            *float64            `json:"hold_to_resume_seconds"`
	HoldToResumeSamples            int                 `json:"hold_to_resume_samples"`
	HoldToResumeUnknown            int                 `json:"hold_to_resume_unknown"`
	// StepsContinued counts observed live continuations and terminal resumes whose
	// resumed-step container started, regardless of the eventual verdict.
	StepsContinued int `json:"steps_continued"`
	// SuccessfulContinuations is the passing subset, not a count of whole runs saved.
	// Neither counter replaces the final unassisted run.
	SuccessfulContinuations int `json:"successful_continuations"`
	FailedSteps             int `json:"failed_steps"`
	// MedianRunMinutes uses completed unassisted runs in the selected window.
	MedianRunMinutes *float64 `json:"median_run_minutes"`
	// Agents counts holds per agent label, else identity; see AssistAgentCount.
	Agents []AssistAgentCount `json:"agents,omitzero"`
}

// AssistAgentCount attributes holds to the label a caller gave on its action,
// else to its identity. The label is unverified: rows stay apart per
// authenticated identity (Actor). Opened counts holds the agent claimed, looked
// at, exec'd, patched or resumed; Resumed and Passed credit each hold's first
// accepted resume. Audits without participant receipts are not attributed.
type AssistAgentCount struct {
	Agent              string `json:"agent"`
	Actor              string `json:"actor"`
	RepairTried        int    `json:"repair_tried"`
	PatchOrResumeTried int    `json:"patch_or_resume_tried"`
	Opened             int    `json:"opened"`
	Resumed            int    `json:"resumed"`
	Passed             int    `json:"passed"`
}

// ClaimStats counts issue claims, not transport sessions or agent heartbeats.
// A nil Claims value means unknown: the snapshot failed, or the window does not end now.
type ClaimStats struct {
	LiveBySource      map[string]int `json:"live_by_source"`
	EndedUnrenewed24h int            `json:"ended_unrenewed_24h"`
}
