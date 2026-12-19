package model

import (
	"encoding/json"
	"github.com/oberthci/oberth/internal/stepmodel"
	"slices"
	"strings"
	"time"
)

// RunTrigger is branch, promotion, schedule or tag.
type RunTrigger string

type AgentEvent struct {
	ID          int64               `json:"id"`
	Kind        string              `json:"kind"`
	At          time.Time           `json:"at"`
	Upstream    string              `json:"upstream,omitempty"`
	IssueID     int64               `json:"issue_id,omitempty"`
	Repo        string              `json:"repo,omitempty"`
	RunID       string              `json:"run_id,omitempty"`
	PromotionID string              `json:"promotion_id,omitempty"`
	Ref         string              `json:"ref,omitempty"`
	ObjectSHA   string              `json:"object_sha,omitempty"`
	CommitSHA   *string             `json:"commit_sha"`
	Summary     string              `json:"summary"`
	NextCommand *stepmodel.NextStep `json:"next_command,omitempty"`
	Data        json.RawMessage     `json:"data,omitempty"`
}

// StandingWatchKinds selects durable CI facts for an owned session watch.
func StandingWatchKinds() []string {
	return []string{string(EventRunHeld), string(EventRunFinished), string(EventPromotionFinished), string(EventPublicationFailed), string(EventReleasePublished)}
}

// CIFactKinds selects the owned CI facts used by CLI, channel and event policy.
func CIFactKinds() []string {
	return slices.Insert(StandingWatchKinds(), 1, string(EventRunHoldEnded))
}

// CIFactIdentifier bounds display identifiers in CI fact text and metadata.
func CIFactIdentifier(id string, maxBytes int) string {
	if id == "" || len(id) > maxBytes {
		return ""
	}
	for _, c := range id {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("._-/:[]", c) {
			continue
		}
		return ""
	}
	return id
}
