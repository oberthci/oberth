package main

import (
	"encoding/json"
	"io"
	"log/slog"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/api"
	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// A CI lifecycle walk cell: real admission, store, service, MCP and native hold
// adapter, with simulated Kubernetes/helper I/O. The secret guard must refuse
// the repair; the control plan proves the same push identity can exec/resume.
func TestPushIdentityRepairLifecycle(t *testing.T) {
	for _, secret := range []bool{false, true} {
		name := "parallel-repair"
		if secret {
			name = "parallel-before-secret"
		}
		t.Run(name, func(t *testing.T) { walkPushRepair(t, secret) })
	}
}

func walkPushRepair(t *testing.T, secret bool) {
	t.Helper()
	f, pods := pushRepairFixture(t, secret)
	lane := apicontract.Caller{Actor: actor.Actor{Identity: "operator", AuthMethod: "cert", Scope: []string{":push", f.run.Repo}}, CredentialID: "pusher"}
	server := pushLifecycleServer(t, f.svc.Bindings(), lane)
	var page apicontract.HoldPage
	if err := json.Unmarshal(heldStatusTool(t, server, "run_hold_list", apicontract.RunHoldListArgs{ID: f.run.ID}), &page); err != nil || len(page.Holds) != 2 {
		t.Fatal(page, err)
	}
	pinPushNotices(t, server, f, page.Holds)
	walkPushHoldActions(t, server, page.Holds, secret)
	want := 2
	if secret {
		want = 0
	}
	if pods.execs != want || pods.reruns != want {
		t.Fatal("unexpected native repair dispatch", pods.execs, pods.reruns)
	}
	if !secret {
		completePushRepair(t, server, f)
	}

	pinPushFinalCalls(t, server, f, page.Holds[0].Step)
}

func pushRepairFixture(t *testing.T, secret bool) (*heldStatusFixture, *holdListReleasePods) {
	t.Helper()
	input := holdWorkflowFixture{document: sourceFreeSiblingWorkflow, defaultHold: true}
	if secret {
		input.document = strings.Replace(input.document, "    - name: build\n", "          - {name: secret, template: secret, dependencies: [build, other]}\n    - name: build\n", 1) + `    - name: secret
      metadata:
        annotations: {oberth.ci/secret-paths: test/key}
      container:
        image: oberth.ci/test:1
        command: [oberth, secretstore, exec, --, 'true']
`
		input.grants = []admissioncontract.GrantEvidence{{Repository: "origin/team/repo", File: ".oberth/build.yaml", Step: "secret", Kind: "secret", Path: "test/key", Revision: "1", State: admissioncontract.StateVerified}}
	}
	f, siblings, _ := siblingStatusFixture(t, input)
	pods := &holdListReleasePods{siblingStatusPods: siblings}
	pods.other.Status.ContainerStatuses[0].Ready = true
	f.config.Pods = pods
	f = heldStatusFor(t, f.owner, f.config, f.run.ID)
	steps, err := f.owner.c.store.Steps(t.Context(), f.run.ID)
	if err != nil {
		t.Fatal(err)
	}
	steps = append(steps, stepmodel.RunStep{Path: f.run.Admission.Plan.Entries[1].Path, Name: "other", Status: stepmodel.StepRunning, AttemptCount: 1,
		Diagnostic: &stepmodel.NativeDiagnostic{Source: "node", WorkflowUID: f.run.Origin.NativeUID()},
		Attempts:   []stepmodel.StepAttempt{{NodeID: "other", PodName: pods.other.Name, Status: stepmodel.StepRunning}}})
	if secret {
		steps = append(steps, stepmodel.RunStep{Path: f.run.Admission.Plan.Entries[2].Path, Name: "secret", Status: stepmodel.StepPending})
	}
	if err := f.owner.c.store.SaveProgress(t.Context(), f.run.ID, stateport.Progress{Steps: steps}); err != nil {
		t.Fatal(err)
	}
	observeReleaseSiblings(t, f)
	return f, pods
}

func completePushRepair(t *testing.T, server *api.Server, f *heldStatusFixture) {
	t.Helper()
	// The fake native controller confirms both repaired steps; no automatic retry.
	steps, err := f.owner.c.store.Steps(t.Context(), f.run.ID)
	reviewClaimOK(t, err)
	for i := range steps {
		steps[i].Status = stepmodel.StepPassed
	}
	reviewClaimOK(t, f.owner.c.store.SaveProgress(t.Context(), f.run.ID, stateport.Progress{Steps: steps}))
	reviewClaimOK(t, f.svc.Finished(t.Context(), service.FinishedRun{RunID: f.run.ID, Status: stepmodel.RunPassed}))
	var final apicontract.WaitResult
	reviewClaimOK(t, json.Unmarshal(heldStatusTool(t, server, "run_wait", apicontract.RunWaitArgs{ID: f.run.ID, Until: "held"}), &final))
	if final.Run == nil || final.Run.Status != stepmodel.RunPassed || len(final.HoldEnds) != 2 {
		t.Fatal("repaired run did not finish with both hold ends", final)
	}
	for _, end := range final.HoldEnds {
		if end.Outcome != "resumed" {
			t.Fatal("unexpected repair outcome", end)
		}
	}
}

func walkPushHoldActions(t *testing.T, server *api.Server, holds []model.LiveHold, secret bool) {
	t.Helper()
	for _, h := range holds {
		heldStatusTool(t, server, "run_hold_claim", apicontract.RunHoldClaimArgs{ID: h.RunID, Step: h.Step, HoldGeneration: h.Generation})
		for _, call := range []struct {
			name string
			args any
		}{
			{"run_hold_exec", apicontract.RunHoldExecArgs{ID: h.RunID, Step: h.Step, Argv: []string{"true"}}},
			{"run_resume", apicontract.RunResumeArgs{ID: h.RunID, Step: h.Step, PodUID: h.PodUID, HoldGeneration: h.Generation}},
		} {
			raw, refused := heldStatusToolReply(t, server, call.name, call.args)
			if refused != secret {
				t.Fatal("repair did not honor secret boundary", call.name, h, string(raw))
			}
			if secret {
				var problem struct{ Code, Reason string }
				if json.Unmarshal(raw, &problem) != nil || problem.Code != "invalid_transition" || problem.Reason != "secret step follows" {
					t.Fatal("unexpected secret refusal", call.name, string(raw))
				}
			}
		}
	}
}

func pinPushFinalCalls(t *testing.T, server *api.Server, f *heldStatusFixture, step string) {
	t.Helper()
	id := f.run.ID
	secret := len(f.run.Admission.Plan.Entries) == 3
	// The owner can release/cancel an active run; repaired runs have closed cycles.
	for _, call := range []struct {
		name         string
		args         any
		code, reason string
		state        string
	}{
		{"run_hold_release", apicontract.RunHoldReleaseArgs{ID: id, Step: step, Category: "other", Reason: "source change"}, "invalid_transition", "hold cycle closed", "hold release requested"},
		{"run_cancel", apicontract.RunCancelArgs{ID: id, Reason: "source change"}, "conflict", "run is already terminal", "running"},
		{"events_wait", apicontract.EventsWaitArgs{Snapshot: true, RunIDs: []string{id}}, "forbidden", "Event watch requires owned CI facts.", ""},
		{"client_renew", apicontract.ClientRenewArgs{CSR: "public-request"}, "unavailable", "A required service is unavailable.", ""},
	} {
		raw, refused := heldStatusToolReply(t, server, call.name, call.args)
		pinPushActionAuthority(t, call.name, raw, refused)
		if secret && call.state != "" {
			var receipt apicontract.Receipt
			if refused || json.Unmarshal(raw, &receipt) != nil || receipt.ID != id || receipt.State != call.state {
				t.Fatal("unexpected push receipt", call.name, string(raw))
			}
			continue
		}
		var problem struct{ Code, Reason string }
		if !refused || json.Unmarshal(raw, &problem) != nil || problem.Code != call.code || problem.Reason != call.reason {
			t.Fatal("unexpected push refusal", call.name, string(raw))
		}
	}
}

func pinPushActionAuthority(t *testing.T, name string, raw []byte, refused bool) {
	t.Helper()
	if strings.Contains(string(raw), "This operation requires more authority.") {
		t.Fatal("push action authority changed", name, string(raw))
	}
	if name == "client_renew" {
		var problem struct{ Code, Remedy string }
		if !refused || json.Unmarshal(raw, &problem) != nil || problem.Code == "forbidden" || problem.Remedy != "Ask the operator to restore the required service before repeating this operation." {
			t.Fatal("unexpected push renewal refusal", string(raw))
		}
	}
}

func pinPushNotices(t *testing.T, server *api.Server, f *heldStatusFixture, holds []model.LiveHold) {
	t.Helper()
	secret := len(f.run.Admission.Plan.Entries) == 3
	var wait apicontract.WaitResult
	if err := json.Unmarshal(heldStatusTool(t, server, "run_wait", apicontract.RunWaitArgs{ID: f.run.ID, Until: "held"}), &wait); err != nil || len(wait.HeldNotices) != 2 {
		t.Fatal("parallel notices missing", wait, err)
	}
	reason := ""
	if secret {
		reason = model.HoldSecretStepReason
	}
	want := []model.HeldNotice{
		{Generation: 1, RunID: f.run.ID, Step: "build", NodeID: "node", PodUID: "held-pod-uid", HeldSince: f.owner.c.clock.Now(), SecondsAfterOpen: 180, FirstCommand: nextFixture("oberth log " + f.run.ID + " build"), Actionable: !secret, Reason: reason},
		{Generation: 1, RunID: f.run.ID, Step: "other", NodeID: "other", PodUID: "other-pod-uid", HeldSince: f.owner.c.clock.Now(), SecondsAfterOpen: 180, FirstCommand: nextFixture("oberth log " + f.run.ID + " other"), Actionable: !secret, Reason: reason},
	}
	for i := range want {
		want[i].Actionable = !secret
		if secret {
			want[i].Reason = "secret step follows"
		}
	}
	if !reflect.DeepEqual(wait.HeldNotices, want) {
		t.Fatalf("notices differ: %+v; want %+v", wait.HeldNotices, want)
	}
	pinPushHoldAvailability(t, holds, secret)

	t.Logf("push notices: %+v", wait.HeldNotices)
}

func pinPushHoldAvailability(t *testing.T, holds []model.LiveHold, secret bool) {
	t.Helper()
	for _, h := range holds {
		if secret && (h.Actionable || h.Reason != "secret step follows") || !secret && !h.Actionable {
			t.Fatal("secret availability lost", h)
		}
	}
}

func pushLifecycleServer(t *testing.T, bindings apicontract.Bindings, caller apicontract.Caller) *api.Server {
	t.Helper()
	registry, err := api.Builtin(bindings)
	if err != nil {
		t.Fatal(err)
	}
	clock := apifake.NewClock()
	server, err := api.New(api.Config{Registry: registry, Auth: apifake.NewAuth(caller), Runtime: clock.Runtime(), Classify: publicerr.Classify,
		FailureLog: slog.New(slog.NewTextHandler(io.Discard, nil)), Observations: apifake.NewObservations(bindings, clock.Now, clock.Nonce)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.BeginDrain)
	return server
}
