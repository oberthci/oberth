package stateport_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestAssistBannerUsesAuditIDsWithoutArgvDigests(t *testing.T) {
	c := model.AssistCycle{Sequence: 1, NodeID: "node", PodUID: "pod", NativeUID: "native", Generation: 1}
	var audits []stateport.HoldAudit
	for i, argv := range [][]string{{"repair", "--token", "guessable-value"}, {"true"}} {
		q := stateport.HoldAction{NodeID: c.NodeID, PodUID: c.PodUID, Argv: argv, Cycle: &stateport.AssistCycleChange{Operation: "exec", NativeUID: c.NativeUID, Generation: 1}}
		a := q.Audit("")
		a.ID = int64(41 + i)
		audits = append(audits, a)
		receipt := q
		receipt.Argv = nil
		receipt.Cycle = &stateport.AssistCycleChange{Operation: "checkpoint", NativeUID: c.NativeUID, Generation: 1, ExecSHA256: a.ArgvSHA256, Exit: new(6 + i)}
		audits = append(audits, receipt.Audit(""))
	}
	banner := stateport.AssistBanner(c, audits, "")
	for i, argc := range []int{3, 1} {
		expected := fmt.Sprintf("[redacted; argc %d; audit %d] -> exit %d", argc, 41+i, 6+i)
		if !strings.Contains(banner, expected) {
			t.Fatal("banner lost audit identity or matched exit", banner, expected)
		}
	}
	for _, a := range audits {
		if strings.Contains(banner, a.ArgvSHA256) {
			t.Fatal("public banner discloses a guessable argv digest", banner)
		}
	}
	if strings.Contains(banner, "guessable-value") {
		t.Fatal("public banner discloses argv", banner)
	}
}

func TestAssistBannerExplainsMissingExit(t *testing.T) {
	c := model.AssistCycle{Sequence: 1, NodeID: "node", PodUID: "pod", NativeUID: "native", Generation: 1}
	for _, test := range []struct {
		name string
		exit *int
		want string
	}{
		{"missing", nil, "unknown (exit code not recorded)"},
		{"zero", new(0), "0"},
		{"one", new(1), "1"},
		{"seven", new(7), "7"},
	} {
		t.Run(test.name, func(t *testing.T) {
			a := stateport.HoldAudit{NodeID: c.NodeID, PodUID: c.PodUID, FailedExit: test.exit, Cycle: &stateport.AssistCycleChange{Operation: "resume", NativeUID: c.NativeUID, Generation: c.Generation}}
			banner := stateport.AssistBanner(c, []stateport.HoldAudit{a}, "")
			if !strings.Contains(banner, "\n- failed: exit "+test.want+"\n") {
				t.Fatal("incorrect failure summary", banner)
			}
		})
	}
}

func TestTruncatedBannerDoesNotGuessLegacyExecReceipt(t *testing.T) {
	c := model.AssistCycle{NodeID: "node", PodUID: "pod", NativeUID: "native", Generation: 1}
	for _, identified := range []bool{false, true} {
		q := stateport.HoldAction{NodeID: c.NodeID, PodUID: c.PodUID, Argv: []string{"repair"}, Cycle: &stateport.AssistCycleChange{Operation: "exec", NativeUID: c.NativeUID, Generation: 1}}
		first := q.Audit("")
		audits := []stateport.HoldAudit{first}
		filler := first
		filler.Cycle = &stateport.AssistCycleChange{Operation: "observe", NativeUID: c.NativeUID, Generation: 1}
		for range 63 {
			audits = append(audits, filler)
		}
		if identified {
			q.Cycle = &stateport.AssistCycleChange{Operation: "exec", NativeUID: c.NativeUID, Generation: 1, ExecID: "visible-command"}
		}
		visible := q.Audit("")
		visible.ID = 65
		audits = append(audits, visible)
		receipt := visible
		receipt.Cycle = &stateport.AssistCycleChange{Operation: "checkpoint", NativeUID: c.NativeUID, Generation: 1, ExecID: q.Cycle.ExecID, ExecSHA256: first.ArgvSHA256, Exit: new(7)}
		audits = append(audits, receipt)
		banner := stateport.AssistBanner(c, audits, "")
		want := "unknown"
		if identified {
			want = "7"
		}
		if !strings.Contains(banner, "audit 65] -> exit "+want+"\n") {
			t.Fatal("receipt matched outside the retained audit window", identified, banner)
		}
	}
}

func TestAssistBannerIgnoresOfferRowsBeforeLimiting(t *testing.T) {
	c := model.AssistCycle{NodeID: "build", PodUID: "pod", NativeUID: "native", Generation: 1}
	var audits []stateport.HoldAudit
	for range stateport.MaxAssistLogAudits {
		audits = append(audits, stateport.HoldAudit{NodeID: c.NodeID, PodUID: c.PodUID, Cycle: &stateport.AssistCycleChange{Operation: "checkpoint", NativeUID: c.NativeUID, Generation: c.Generation}})
	}
	before := stateport.AssistBanner(c, audits, "")
	for _, outcome := range []string{"", "expired"} {
		audits = append(audits, stateport.HoldAudit{Kind: "offer", NodeID: c.NodeID, PodUID: c.PodUID, Cycle: &stateport.AssistCycleChange{Operation: "offer", NativeUID: c.NativeUID, Generation: c.Generation, Outcome: outcome}})
	}
	if got := stateport.AssistBanner(c, audits, ""); got != before {
		t.Fatal("offer receipts changed the displayed audit window", got, before)
	}
}
