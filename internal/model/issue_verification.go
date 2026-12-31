package model

import (
	"time"

	"github.com/oberthci/oberth/internal/publicerr"
)

// IssueVerification pins the delivered fix and its original branch pusher
// for display. Confirmation checks all non-tag pushes of this SHA.
type IssueVerification struct {
	SHA    string `json:"sha"`
	Pusher string `json:"pusher,omitempty"`
}

// VerificationLinkPinned prevents a different branch or historical delivery
// from replacing the original work, including after a rejection.
func (v Issue) VerificationLinkPinned() bool {
	return v.VerifyLive && v.Branch != ""
}

// CanLinkRelease selects open manual issues with a code link and no pending check.
func (v Issue) CanLinkRelease() bool {
	return v.State == IssueOpen && v.Kind == IssueManual && v.Repo != "" && v.Branch != "" && v.AwaitingVerification == nil
}

// LinkRelease considers the first delivery of the linked head. Republishing
// an old commit does not turn it into a new fix for a live check.
func (v *Issue) LinkRelease(promotions []Promotion, publications []Publication, head string) (bool, error) {
	first, found := FirstIssueRelease(promotions, publications, *v, head)
	if !found {
		return false, nil
	}
	if v.VerifyLive && (!first.Time.After(v.CreatedAt) || v.ReopenedAt != nil && !first.Time.After(*v.ReopenedAt)) {
		return false, publicerr.New(publicerr.InvalidTransition, "Release predates the live check.", "Link a fresh branch or a fix first released after the issue opened or reopened.", nil)
	}
	v.ReleasedIn = first.ReleaseTag
	return true, nil
}

// CheckManualClosure also guards deletion. Reject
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
			return publicerr.New(publicerr.Forbidden, "The fix pusher is unknown.", "Reject and submit an identified fix, or ask an installation admin to close with a reason.", nil)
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
