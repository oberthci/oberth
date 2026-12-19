package argojob_test

import (
	"context"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
)

// The observer's held notice carries the listing's block, so an agent woken by
// it can release the hold without opening it first. A later secret step is no
// block: whether a repair may reach it depends on who repairs, so it is offered.
func TestObservedHeldNoticeCarriesBlock(t *testing.T) {
	for reason, block := range map[string]string{model.HoldSecretStepReason: "", model.HoldDeadlineReason: model.HoldDeadlineReason} {
		t.Run(reason, func(t *testing.T) {
			f := blockedHoldFixture(t, reason)
			var notices []model.HeldNotice
			f.config.Reporter.(*reportSpy).HeldFunc = func(_ context.Context, h model.HeldNotice) error {
				notices = append(notices, h)
				return nil
			}
			compositionOK(t, newTestExecutor(t, f.config).ObserveHoldsForTest(t.Context(), f.request.Binding))
			if len(notices) != 1 || notices[0].Actionable == (block != "") || notices[0].Reason != block || notices[0].Blocked() != (block != "") {
				t.Fatal("held notice changed the block", reason, notices)
			}
		})
	}
}

func blockedHoldFixture(t *testing.T, reason string) *liveResumeFixture {
	t.Helper()
	if reason == model.HoldDeadlineReason {
		f := nativeDeadlineResume(t)
		f.pods.Object.Spec.ActiveDeadlineSeconds = new(int64(21))
		return f
	}
	f := liveResume(t)
	nativeHeldSiblings(t, f)
	f.pods.ExecFunc = actionableTransport(f, 1)
	owner := f.config.Runs.(*statefake.Runs)
	r, err := owner.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	r.Admission.Plan.Entries[1].SecretRoute = true
	owner.SeedRun(r)
	return f
}
