package model

import "time"

// AssistStats describes a bounded cohort of runs, selected by recorded start.
// CoveredThrough and CoveredSequence identify the last fully loaded run in
// SQLite millisecond start/sequence descending order, not a collection watermark.
type AssistStats struct {
	Since               time.Time         `json:"since"`
	Until               time.Time         `json:"until"`
	RowCap              int               `json:"row_cap"`
	PartialReason       string            `json:"partial_reason"`
	CoveredSequence     int64             `json:"covered_sequence"`
	Partial             bool              `json:"partial"`
	CoveredThrough      *time.Time        `json:"covered_through"`
	ParticipantsSince   *time.Time        `json:"participants_since"`
	ParticipantsPartial bool              `json:"participants_partial"`
	RefusalsSince       *time.Time        `json:"refusals_since"`
	Claims              *ClaimStats       `json:"claims"`
	Totals              AssistStatsCounts `json:"totals"`
	Repositories        []AssistRepoStats `json:"repositories"`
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
	HoldsOnlyOpened            int                 `json:"holds_only_opened"`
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
	Agents []AssistAgentCount `json:"agents"`
}

// AssistAgentCount attributes holds to the label a caller gave on its claim,
// exec or resume, else to its identity. The label is unverified: rows stay
// apart per authenticated identity (Actor). Opened counts holds the agent
// claimed, exec'd or resumed; Resumed and Passed credit each hold's first
// accepted resume. Audits without participant receipts are not attributed.
type AssistAgentCount struct {
	Agent   string `json:"agent"`
	Actor   string `json:"actor"`
	Opened  int    `json:"opened"`
	Resumed int    `json:"resumed"`
	Passed  int    `json:"passed"`
}

// ClaimStats counts issue claims, not transport sessions or agent heartbeats.
// A nil Claims value means unknown: the snapshot failed, or the window does not end now.
type ClaimStats struct {
	LiveBySource      map[string]int `json:"live_by_source"`
	EndedUnrenewed24h int            `json:"ended_unrenewed_24h"`
}
