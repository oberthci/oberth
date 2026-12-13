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
