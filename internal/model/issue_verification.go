package model

import (
	"time"

	"github.com/oberthci/oberth/internal/publicerr"
)

// IssueVerification pins the delivered fix and its original branch pusher
// for display. Confirmation also checks every push of this SHA.
type IssueVerification struct {
	SHA    string `json:"sha"`
	Pusher string `json:"pusher,omitempty"`
}

// CheckManualClosure also guards deletion and clearing the opt-in. Reject
// resets delivery, but the next fix still needs independent confirmation.
func (v Issue) CheckManualClosure() error {
	if v.AwaitingVerification != nil {
		return publicerr.New(publicerr.InvalidTransition, "Release awaits verification.", "Use issue_append with verification confirm or reject and a note.", nil)
	}
	if v.VerifyLive && v.State == IssueOpen {
		return publicerr.New(publicerr.InvalidTransition, "Live verification required.", "Deliver the fix, then ask a non-pusher to confirm it with issue_append.", nil)
	}
	return nil
}

// VerifyRelease applies a decision to the same revision as the appended note.
func (v *Issue) VerifyRelease(verdict, actor string, now time.Time, pushed bool) error {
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
		if pending.Pusher == actor || pushed {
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
