package stepmodel

import "testing"

func TestHeldStepRemainsActive(t *testing.T) {
	steps := []RunStep{{Status: StepHeld, DisplayReason: "held for a fix"}}
	counts, err := CountSteps(steps, true)
	status, reason := Progress(RunQueued, "", steps, "")
	if !StepHeld.Valid() || !steps[0].Started() || err != nil || counts != (LogicalStepCounts{Total: 1, Exact: true, Running: 1}) || status != RunRunning || reason != "held for a fix" {
		t.Fatal("held step lost active execution", counts, status, reason, err)
	}
}

func TestHeldWaitVocabulary(t *testing.T) {
	if !NativeWait(ReasonHeld) || NativeWait("held for debugging") {
		t.Fatal("native waits must use only the current held reason")
	}
}
