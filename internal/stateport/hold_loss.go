package stateport

import (
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// HoldReceiptOutcome uses the existing word "failed" for a lost hold. A
// plain failed cycle remains a resume result.
func HoldReceiptOutcome(end model.HoldEnd) string {
	if end.Outcome == "lost" && stepmodel.HoldLossReason(end.Reason) {
		return string(stepmodel.StepFailed)
	}
	return stepmodel.HoldEndOutcome(end.Outcome)
}

func LostHoldOffer(a HoldAudit, cause string) HoldAudit {
	return HoldAudit{Kind: "offer", Step: a.Step, NodeID: a.NodeID, PodUID: a.PodUID,
		Cycle: &AssistCycleChange{Operation: "offer", NativeUID: a.Cycle.NativeUID,
			Generation: a.Cycle.Generation, RestartCount: a.Cycle.RestartCount, Outcome: "lost", Cause: cause},
	}
}

func (a HoldAudit) ClosesBeforeLoss() bool {
	if a.Cycle == nil {
		return false
	}
	if a.Cycle.Operation == "finish" {
		return a.Cycle.Outcome == "passed" || a.Cycle.Outcome == "failed" || a.Cycle.Outcome == "expired"
	}
	// Resume intent precedes dispatch. The journal's unique end key protects
	// an acknowledged dispatch while allowing a loss after an uncertain one.
	return a.Cycle.Operation != "resume" && a.ClosesHeldInterval() && a.Cycle.Outcome != "unknown"
}
