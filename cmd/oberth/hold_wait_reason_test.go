package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/model"
)

func TestPublicHoldWaitReasonStates(t *testing.T) {
	f, pods, _ := heldLogReader(t)
	pickups := trackLogPickups(pods)
	previous := pods.ExecFunc
	heldSince := f.owner.c.clock.Now().Add(-time.Minute)
	remaining := heldSince.Add(5 * time.Minute).Sub(f.owner.c.clock.Now()).Milliseconds()
	pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if len(q.Command) > 1 && q.Command[1] == "status" {
			_, err := fmt.Fprintf(q.Err, `oberth-hold: {"t":"held","generation":1,"ttl":1800,"heldSince":%q,"remaining_ms":%d}`, heldSince.Format(time.RFC3339), remaining)
			return err
		}
		return previous(ctx, q)
	}
	f.observe(t)
	f.owner.native = f.observed
	server := liveLogAPI(t, f.svc.Bindings())
	for _, phase := range []string{"offered", "read again", "picked up", "ended"} {
		t.Run(phase, func(t *testing.T) {
			want := "held; not picked up yet, 4 min left"
			if phase == "read again" {
				remaining = 3 * 60 * 1000
				f.observe(t)
				f.owner.native = f.observed
				want = "held; not picked up yet, 3 min left"
			}
			if phase == "picked up" {
				heldStatusTool(t, server, "run_logs", apicontract.RunLogsArgs{ID: f.run.ID, Step: "build", Tail: new(true)})
				want = "held for a fix"
				remaining = 30 * 60 * 1000
				f.observe(t)
				f.owner.native = f.observed
			}
			if phase == "ended" {
				pods.Object.Status.ContainerStatuses = nil
				want = ""
			}
			checkPublicWaitReason(t, f, want, remaining)
		})
	}
	if *pickups != 1 {
		t.Fatal("passive reads changed pickup", *pickups)
	}
}

func checkWaitRunReason(t *testing.T, raw []byte, want string, remaining int64) {
	t.Helper()
	var run apicontract.RunRecord
	if err := json.Unmarshal(raw, &run); err != nil || len(run.Steps) != 1 || run.Steps[0].DisplayReason != want {
		t.Fatalf("run reason differs: %s (%v); want %q", raw, err, want)
	}
	if len(run.Holds) == 1 && (run.Holds[0].SecondsAfterOpen != 1800 || run.Holds[0].RemainingMS != remaining) {
		t.Fatal("run countdown replaced the live end with configured TTL", run.Holds[0], remaining)
	}
	if len(want) > 40 || strings.ContainsAny(want, "\r\n") {
		t.Fatal("reason must be readable whole", want)
	}
}

func checkPublicWaitReason(t *testing.T, f *heldStatusFixture, want string, remaining int64) {
	t.Helper()
	holdReason, holdCount := want, 1
	if want == "held for a fix" {
		holdReason = ""
	}
	if want == "" {
		holdCount = 0
	}
	server := liveLogAPI(t, f.svc.Bindings())
	for _, raw := range [][]byte{
		heldStatusTool(t, server, "run_get", apicontract.RunGetArgs{ID: f.run.ID}),
		siblingWebRead(t, server, "/api/runs/"+f.run.ID+"?view=dashboard", ""),
	} {
		checkWaitRunReason(t, raw, want, remaining)
	}
	var page apicontract.HoldPage
	if err := json.Unmarshal(heldStatusTool(t, server, "run_hold_list", apicontract.RunHoldListArgs{ID: f.run.ID}), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Holds) != holdCount || holdCount == 1 && (page.Holds[0].Reason != holdReason || page.Holds[0].RemainingMS != remaining) {
		t.Fatal("MCP hold list differs", page)
	}
	checkCLIWaitReason(t, f, want, remaining)
}

func checkCLIWaitReason(t *testing.T, f *heldStatusFixture, want string, remaining int64) {
	t.Helper()
	out, diagnostic, code := runAgreementCLI(t, f, []string{"run", "get", f.run.ID, "--json"})
	if code != 0 {
		t.Fatal("CLI JSON failed", code, diagnostic)
	}
	checkWaitRunReason(t, []byte(out), want, remaining)
	if strings.HasPrefix(want, "held; not picked up") {
		now := f.owner.c.clock.Now()
		want = model.HoldReason(now, now.Add(time.Duration(remaining)*time.Millisecond), nil, false)
	}
	out, diagnostic, code = runAgreementCLI(t, f, []string{"run", "get", f.run.ID})
	if code != 0 || !strings.Contains(out, want) || want == "" && strings.Contains(out, "not picked up") {
		t.Fatal("CLI reason differs", code, out, diagnostic)
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "not picked up") && !strings.Contains(line, want) {
			t.Fatal("CLI reason was split", line)
		}
	}
}
