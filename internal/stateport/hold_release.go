package stateport

import (
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

// CheckHoldRelease prevents inspection/resume after release intent.
func CheckHoldRelease(state string) error {
	switch state {
	case "pending":
		return publicerr.New(publicerr.Conflict, model.HoldReleasePendingReason, "Retry run_hold_abandon for this step to finish releasing the hold.", nil)
	case "released":
		return publicerr.New(publicerr.Conflict, model.HoldReleasedReason, "List holds again before choosing another action.", nil)
	}
	return nil
}
