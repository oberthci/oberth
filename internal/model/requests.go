package model

import (
	"slices"

	"github.com/oberthci/oberth/internal/actor"
)

// ScheduleNotify is bound to the admitted schedule, independent of the run's source ref.
type ScheduleNotify struct {
	IssueOnFailure bool   `json:"issue_on_failure,omitempty"`
	Step           string `json:"step,omitempty"`
	Parameter      string `json:"parameter,omitempty"`
}

// CIRequest carries an attributed ref update; release authority is decided by admission.
type CIRequest struct {
	CommitIssueIDs       []int64     `json:"-"`
	ReceiveID            string      `json:"receive_id"`
	Repo                 string      `json:"repo"`
	Ref                  string      `json:"ref"`
	PreviousSHA          string      `json:"previous_sha"`
	ObjectSHA            string      `json:"object_sha"`
	CommitSHA            *string     `json:"commit_sha"`
	Actor                actor.Actor `json:"actor"`
	Trigger              RunTrigger  `json:"trigger"`
	ScheduleEntry        string      `json:"schedule_entry"`
	Assist               *bool       `json:"assist,omitempty"`
	AssistDefault        bool        `json:"assist_default,omitempty"`
	ResumeFallback       string      `json:"resume_fallback,omitempty"`
	ResumeFallbackDetail string      `json:"resume_fallback_detail,omitempty"`
	ReviewOnly           bool        `json:"review_only,omitempty"`
	RequestedFile        string      `json:"requested_file,omitempty"`
}

// PushedSHA prefers the peeled commit. A parked ref may only have its object ID.
func (v CIRequest) PushedSHA() string {
	if v.CommitSHA != nil && *v.CommitSHA != "" {
		return *v.CommitSHA
	}
	return v.ObjectSHA
}

func (v CIRequest) Clone() CIRequest {
	v.CommitSHA = copyPointer(v.CommitSHA)
	v.Assist = copyPointer(v.Assist)
	v.Actor = v.Actor.Clone()
	v.CommitIssueIDs = slices.Clone(v.CommitIssueIDs)
	return v
}
