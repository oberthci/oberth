package main

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestRunWaitMixedRefusalReason(t *testing.T) {
	seed, refusal := mixedRefusalStatus(t)
	for _, format := range []string{"text", "text-detail", "json"} {
		t.Run(format, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { checkMixedRefusalCLI(t, frozenRefusalStatus(t, seed), refusal, format) })
		})
	}
}

func mixedRefusalStatus(t *testing.T) (*heldStatusFixture, model.LiveHold) {
	t.Helper()
	seed, pods, _ := newSiblingStatusFixture(t)
	pods.Object.Spec.ActiveDeadlineSeconds = new(int64(1))
	pods.Object.Status.StartTime = new(meta.NewTime(seed.owner.c.clock.Now().Add(-500 * time.Millisecond)))
	pods.other.Status.ContainerStatuses[0].Ready = true
	seed.config.Pods = &holdListReleasePods{siblingStatusPods: pods}
	observeReleaseSiblings(t, seed)
	rows, err := seed.observed.LiveHolds(t.Context(), seed.run)
	if err != nil || len(rows) != 2 {
		t.Fatal("native sibling fixture", rows, err)
	}
	refused, usable := 0, 0
	var refusal model.LiveHold
	for _, h := range rows {
		if !h.Actionable && h.Reason == "native deadline too soon" {
			refused++
			refusal = h
		}
		if h.Actionable {
			usable++
		}
	}
	if refused != 1 || usable != 1 {
		t.Fatal("native fixture must have one refusal and one usable hold", rows)
	}
	return seed, refusal
}

func checkMixedRefusalCLI(t *testing.T, f *heldStatusFixture, refusal model.LiveHold, format string) {
	t.Helper()
	calls := &refusalWaitCalls{}
	app, out, diagnostic := fixtureCaller(t, countedRefusalBindings(t, f, calls), refusalCaller(f))
	app.config.Now = refusalNow
	args := []string{"run", "wait", f.run.ID, "--until", "held", "--timeout-s", "3"}
	if format == "text-detail" {
		args = append(args, "--detail")
	}
	if format == "json" {
		args = append(args, "--json")
	}
	if code := app.run(t.Context(), args); code != 0 {
		t.Fatal(code, out.String(), diagnostic.String())
	}
	calls.require(t, 1, 1)
	if format == "json" {
		requireMixedRefusalJSON(t, out.Bytes(), refusal)
	} else {
		requireMixedRefusalText(t, out.String(), refusal)
	}
	if !strings.Contains(out.String(), refusal.Reason) {
		t.Fatal("reported refusal without its reason", out.String())
	}
	if format != "text" && (refusal.Detail == "" || !strings.Contains(strings.Join(strings.Fields(out.String()), " "), strings.Join(strings.Fields(refusal.Detail), " "))) {
		t.Fatal("reported refusal without its real detail", out.String())
	}
}

func requireMixedRefusalJSON(t *testing.T, data []byte, refusal model.LiveHold) {
	t.Helper()
	var result apicontract.WaitResult
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}
	if result.Run == nil || result.Run.DisplayReason != "held for a fix" || result.TimedOut || len(result.HeldNotices) != 2 || len(result.HoldRefusals) != 1 {
		t.Fatal("mixed response lost notice/refusal scope", result)
	}
	r := result.HoldRefusals[0]
	// The hold list adds the pickup command and route; the native row has neither.
	want := refusal.HeldNotice
	want.RepairRoute = model.HoldRepairRoute(want.PatchOnly)
	want.FirstCommand = nextFixture("oberth log " + refusal.RunID + " " + refusal.Step)
	want.Reason = "" // The refusal's own reason field carries it on the wire.
	if !reflect.DeepEqual(r.HeldNotice, want) || r.Reason != refusal.Reason || r.Detail != refusal.Detail {
		t.Fatal("mixed response did not reuse native identity/reason/detail", r, refusal)
	}
}

func requireMixedRefusalText(t *testing.T, text string, refusal model.LiveHold) {
	t.Helper()
	if strings.Count(text, "next: oberth run resume ") != 1 || !strings.Contains(text, "--step other") || strings.Contains(text, "--step build") || !strings.Contains(text, waitHoldKey(refusal.HeldNotice)) {
		t.Fatal("mixed advice or identity is wrong", text)
	}
}
