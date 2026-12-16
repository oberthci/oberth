package service_test

import (
	"context"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestWaitHeldUsesListedActionability(t *testing.T) {
	for _, mode := range []string{"actionable", "refused", "sibling wait", "native deadline", "unknown", "rerunning", "old run", "no generation"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := heldFixture(t)
				h := fixtureHold(runID)
				h.State, h.Actionable = "held", true
				h = waitEligibilityHold(h, mode)
				f.holds.setLive(runID, []model.LiveHold{h})
				reports := map[string]bool{"actionable": true, "refused": true, "sibling wait": true, "native deadline": true}[mode]
				result, err := f.s.Wait(t.Context(), caller(), viewQuery{ID: runID, Until: "held"}, time.Second)
				if err != nil || result.Run == nil || result.TimedOut == reports {
					t.Fatal("wait disagrees with listed eligibility", mode, result, err)
				}
				if reports && mode != "actionable" {
					if result.Run.DisplayReason != h.Reason || !strings.Contains(result.Run.Detail, h.Detail) || strings.Contains(result.Run.Detail, "verified live") {
						t.Fatal("wait hid the listed refusal", result.Run)
					}
				}
			})
		})
	}
}

func TestWaitHeldUsesOneSnapshotForReadinessAndSummary(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := heldFixture(t)
		h := fixtureHold(runID)
		reads := 0
		f.holds.Listing = func(context.Context, stateport.Run) ([]model.LiveHold, error) {
			reads++
			h.Actionable = reads == 1
			return []model.LiveHold{h}, nil
		}
		result, err := f.s.Wait(t.Context(), caller(), viewQuery{ID: runID, Until: "held"}, time.Second)
		if err != nil || result.TimedOut || reads != 1 || result.Run == nil || result.Run.DisplayReason != "held for a fix" {
			t.Fatal("wait mixed eligibility snapshots", result, reads, err)
		}
	})
}

func waitEligibilityHold(h model.LiveHold, mode string) model.LiveHold {
	switch mode {
	case "refused":
		h.Actionable, h.Reason, h.Detail = false, "resume could not start", "Workflow is shutting down: Stop"
	case "native deadline":
		h.Actionable, h.Reason, h.Detail = false, "native deadline too soon", "Only 1 s remain before the native deadline; push the fix in a commit, with a longer activeDeadlineSeconds if needed."
	case "sibling wait":
		h.Actionable, h.Reason, h.Detail = false, "resume after 1 active step", "waiting: another step is still running"
	case "unknown":
		h.AvailabilityUnknown = true
	case "rerunning":
		h.State = "rerunning"
	case "old run":
		h.RunID = "old"
	case "no generation":
		h.Generation = 0
	}
	return h
}
