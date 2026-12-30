package model

import (
	"time"

	"github.com/oberthci/oberth/internal/publicerr"
)

// IssueVerification pins the delivered fix, independent of later pushes or claims.
type IssueVerification struct {
	SHA    string `json:"sha"`
	Pusher string `json:"pusher,omitempty"`
}

func (v Issue) VerificationPending() error {
	if v.AwaitingVerification == nil {
		return nil
	}
	return publicerr.New(publicerr.InvalidTransition, "Release awaits verification.", "Use issue_append with verification confirm or reject and a note.", nil)
}

// VerifyRelease applies a decision to the same revision as the appended note.
func (v *Issue) VerifyRelease(verdict, actor string, now time.Time) error {
	if verdict == "" {
		return nil
	}
	pending := v.AwaitingVerification
	if pending == nil || v.State != IssueOpen {
		return publicerr.New(publicerr.InvalidTransition, "No release awaits verification.", "Read issue_get before verifying a delivered fix.", nil)
	}
	switch verdict {
	case "confirm":
		if pending.Pusher == "" {
			return publicerr.New(publicerr.Forbidden, "The fix pusher is unknown.", "Reject with a note and submit a new fix from an identified uplink.", nil)
		}
		if pending.Pusher == actor {
			return publicerr.New(publicerr.Forbidden, "Confirmation needs a different uplink.", "Ask another uplink to confirm the fix or reject it with a note.", nil)
		}
		v.State, v.ClosedAt, v.ClosedBy = IssueClosed, &now, actor
	case "reject":
		v.ReopenedAt, v.ReleasedIn = &now, ""
	default:
		return workspaceInvalid("invalid verification", "Use confirm or reject with a note.")
	}
	v.AwaitingVerification = nil
	return nil
}

func (v IssuePatch) EditAction() string {
	if v.Verification == "confirm" {
		return "issue.close"
	}
	return "issue.update"
}
