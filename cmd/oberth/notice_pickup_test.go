package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestNoticeCLIFirstCommandReadsHeldStep(t *testing.T) {
	f, helper := productionHoldChain(t, false, "inline")
	f.listAndWait(t, 1)
	out := string(f.run(t, 0, "run", "wait", f.status.run.ID, "--until", "held"))
	var command string
	notice := false
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "Held ") {
			notice = true
		}
		if notice && strings.HasPrefix(line, "next: oberth log ") {
			command = strings.TrimPrefix(line, "next: ")
			break
		}
	}
	words, ok := shellWords(command)
	if !ok || len(words) != 4 {
		t.Fatal("missing exact log pickup", out)
	}
	checkNoticeLogCommand(t, command, f.status.run.ID)
	f.run(t, 1, words[1:]...)
	if helper.reruns != 0 || helper.execs != 0 {
		t.Fatal("pickup dispatched work", helper)
	}
	checkNoticeCLIFields(t, out)
}

func checkNoticeLogCommand(t *testing.T, command, id string) {
	t.Helper()
	fields, err := readPrinted(t, command)
	if err != nil || fields["arg0"] != id || fields["arg1"] != "[2].unit" {
		t.Fatal("first command is not a held-step log read", command, fields, err)
	}
}

func checkNoticeCLIFields(t *testing.T, out string) {
	t.Helper()
	if !strings.Contains(out, "open_by") || !strings.Contains(out, "seconds_after_open 1200") || !strings.Contains(out, "exec possible") {
		t.Fatal("CLI lost timing or capability", out)
	}
}

func TestNoticeCLIPatchOnly(t *testing.T) {
	f := newHeldStatusFixture(t)
	f.observe(t)
	raw := heldStatusTool(t, liveLogAPI(t, f.svc.Bindings()), "run_hold_list", apicontract.RunHoldListArgs{ID: f.run.ID})
	var page apicontract.HoldPage
	if err := json.Unmarshal(raw, &page); err != nil || len(page.Holds) != 1 {
		t.Fatal(string(raw), err)
	}
	result := apicontract.WaitResult{Run: &f.run.RunSummary, HeldNotices: []model.HeldNotice{page.Holds[0].HeldNotice}}
	result.HeldNotices[0].PatchOnly = true
	result.HeldNotices[0].Guidance = "Find the cause, or release and fix in a commit."
	a, out, _ := fixture(t, f.svc.Bindings())
	data, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	notice := result.HeldNotices[0]
	notice.RunID = result.Run.ID
	listed := notice
	listed.Actionable = true
	holds := []model.LiveHold{{HeldNotice: listed, PodName: "pod"}}
	if err = a.nextHoldCommand(data, true, holds, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "patch only; no exec") || !strings.Contains(out.String(), result.HeldNotices[0].Guidance) {
		t.Fatal(out.String())
	}
}
