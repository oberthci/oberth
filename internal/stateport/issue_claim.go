package stateport

import (
	"fmt"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"time"
)

// CheckIssueClaim binds restricted lane access to the current durable owner.
func (a Action) CheckIssueClaim(v model.Issue, now time.Time) error {
	if !a.Caller.PushOnly() {
		return nil
	}
	if a.Actor == a.Caller.Identity && a.Caller.CanTouchRepository(v.Repo) && v.State == model.IssueOpen && v.Lock != nil && v.Lock.Owner == a.Actor && v.Lock.Live(now) {
		return nil
	}
	return publicerr.New(publicerr.Forbidden, "Issue needs your live claim.", fmt.Sprintf("Claim from fix/%d-<slug> by parked push: git push oberth HEAD", v.ID), nil)
}

// CheckIssueAttribution permits completed work without a current claim, while
// preserving restricted access and another owner's live work.
func (a Action) CheckIssueAttribution(v model.Issue, now time.Time) error {
	if err := a.CheckIssueClaim(v, now); err != nil {
		return err
	}
	if v.Lock != nil && v.Lock.Owner != a.Actor {
		return a.CheckWorkHolder(v.Lock, now)
	}
	return nil
}
