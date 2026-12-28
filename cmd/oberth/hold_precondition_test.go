package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/model"
)

func TestHoldClaimRejectsEmptyOrStalePodUID(t *testing.T) {
	f, h := nativeRefusalStatus(t)
	step := f.run.StepNames().StepSelector(h.Step)
	useNativeHoldPort(t, f, func() []model.LiveHold { return []model.LiveHold{h} }, func() {})
	for _, pod := range []string{"old-pod", ""} {
		_, diag, code := runAgreementCLI(t, f, []string{"run", "hold", "claim", f.run.ID, step, "--pod-uid", pod, "--hold-generation", fmt.Sprint(h.Generation), "--note", "investigating generator"})
		if pod != "" && (code == 0 || !strings.Contains(diag, "hold pod changed")) {
			t.Fatal("stale claim control failed", code, diag)
		}
		out, _, listCode := runAgreementCLI(t, f, []string{"run", "hold", "list", f.run.ID, "--json"})
		if listCode != 0 {
			t.Fatal("could not check participants")
		}
		recorded := strings.Contains(out, "investigating generator")
		if code == 0 || recorded {
			t.Fatal("blank --pod-uid became a generation-only claim on current Pod")
		}
	}
}
