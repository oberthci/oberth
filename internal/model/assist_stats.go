package model

import "time"

// AssistStats describes a bounded cohort of runs, selected by recorded start.
// CoveredThrough and CoveredSequence identify the last fully loaded run in
// SQLite millisecond start/sequence descending order, not a collection watermark.
type AssistStats struct {
	Since           time.Time         `json:"since"`
	Until           time.Time         `json:"until"`
	RowCap          int               `json:"row_cap"`
	PartialReason   string            `json:"partial_reason"`
	CoveredSequence int64             `json:"covered_sequence"`
	Partial         bool              `json:"partial"`
	CoveredThrough  *time.Time        `json:"covered_through"`
	RefusalsSince   *time.Time        `json:"refusals_since"`
	Totals          AssistStatsCounts `json:"totals"`
	Repositories    []AssistRepoStats `json:"repositories"`
}

type AssistRepoStats struct {
	Repo string `json:"repo"`
	AssistStatsCounts
}

type AssistReasonCount struct {
	Reason string `json:"reason"`
	Count  int    `json:"count"`
}

// Nil durations mean unknown; zero is reserved for a measured zero duration.
// UnrecordedHoldReasons partitions FailedStepsWithoutRecordedHold using saved
// evidence, without claiming an offer was refused.
type AssistStatsCounts struct {
	AssistedFailedRuns             int                 `json:"assisted_failed_runs"`
	HoldsOffered                   int                 `json:"holds_offered"`
	FailedStepsWithoutRecordedHold int                 `json:"failed_steps_without_recorded_hold"`
	UnrecordedHoldReasons          []AssistReasonCount `json:"unrecorded_hold_reasons"`
	HoldsNotOffered                int                 `json:"holds_not_offered"`
	NotOfferedReasons              []AssistReasonCount `json:"not_offered_reasons"`
	ExecSessions                   int                 `json:"exec_sessions"`
	Resumes                        int                 `json:"resumes"`
	ResumedPassedRuns              int                 `json:"resumed_passed_runs"`
	ResumedFailedRuns              int                 `json:"resumed_failed_runs"`
	ResumedUnknownRuns             int                 `json:"resumed_unknown_runs"`
	PatchesCaptured                int                 `json:"patches_captured"`
	ReleasedHolds                  int                 `json:"released_holds"`
	AbandonReasons                 []AssistReasonCount `json:"abandon_reasons"`
	ExpiredHolds                   int                 `json:"expired_holds"`
	Refusals                       []AssistReasonCount `json:"refusals"`
	HoldToResumeSeconds            *float64            `json:"hold_to_resume_seconds"`
	HoldToResumeSamples            int                 `json:"hold_to_resume_samples"`
	HoldToResumeUnknown            int                 `json:"hold_to_resume_unknown"`
	TimeSavedSeconds               *float64            `json:"time_saved_seconds"`
	MedianTimeSavedSeconds         *float64            `json:"median_time_saved_seconds"`
	TimeSavedResumes               int                 `json:"time_saved_resumes"`
	TimeSavedUnknown               int                 `json:"time_saved_unknown"`
	TimeSavedMethods               []AssistReasonCount `json:"time_saved_methods,omitempty"`
	TimeSavedUnknownReasons        []AssistReasonCount `json:"time_saved_unknown_reasons"`
}
