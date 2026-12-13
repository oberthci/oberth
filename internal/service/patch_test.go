package service_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"reflect"
	"strings"
	"testing"
)

func TestDefaultOfferPatchChecksPusherBeforePreparingAndReading(t *testing.T) {
	for _, prepared := range []bool{false, true} {
		t.Run(fmt.Sprint(prepared), func(t *testing.T) {
			f := heldFixture(t)
			r, err := f.store.Run(t.Context(), runID)
			if err != nil {
				t.Fatal(err)
			}
			r.Origin.AssistDefault = true
			f.store.native.SeedRun(r)
			f.holds.PatchFunc = func(context.Context, stateport.Run, apicontract.RunPatchArgs) (apicontract.RunPatch, error) {
				t.Fatal("unauthorized patch read reached native")
				return apicontract.RunPatch{}, nil
			}
			var call apicontract.Call[apicontract.RunPatch]
			if prepared {
				call, err = f.s.PrepareRunPatch(t.Context(), workerCaller(), apicontract.RunPatchArgs{ID: runID})
				if err != nil {
					t.Fatal("pusher could not prepare patch", err)
				}
			}
			r.Origin.Actor = "another-pusher"
			f.store.native.SeedRun(r)
			if !prepared {
				call, err = f.s.PrepareRunPatch(t.Context(), workerCaller(), apicontract.RunPatchArgs{ID: runID})
				checkDefaultHoldRefusal(t, err)
				if call != nil {
					t.Fatal("non-pusher prepared patch read")
				}
				return
			}
			got, err := call(t.Context())
			checkDefaultHoldRefusal(t, err)
			assertDeniedPatch(t, got, err)
		})
	}
}

func TestAssistPatchEqualPrivilegeOnly(t *testing.T) {
	exec, _ := apicontract.Required("run_hold_exec")
	patch, _ := apicontract.Required("run_patch")
	if exec != patch {
		t.Fatal("patch added a disclosure role")
	}
	for _, mode := range []string{"allowed", "wrong-repository", "revoked-before-page", "revoked-during-page", "scope-changed-during-page", "metrics", "unauthenticated"} {
		t.Run(mode, func(t *testing.T) { checkPatchAuthority(t, mode, stepmodel.RunRunning) })
	}
}
func alterPatchActor(f *fixture, mode string) {
	f.store.mu.Lock()
	defer f.store.mu.Unlock()
	a := caller()
	switch mode {
	case "revoked-before-page", "revoked-during-page":
		delete(f.store.Actors, a.Fingerprint)
		return
	case "wrong-repository", "scope-changed-during-page":
		a.Scope = []string{"other"}
	case "metrics":
		a.Scope = []string{"metrics"}
	}
	f.store.Actors[a.Fingerprint] = a
}
func checkPatchAuthority(t *testing.T, mode string, status stepmodel.RunStatus) {
	t.Helper()
	f := heldFixture(t)
	r, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	r.Status, r.FinishedAt = status, new(f.c.Now())
	f.store.native.SeedRun(r)
	a := workerCaller()
	calls := 0
	f.holds.PatchFunc = func(_ context.Context, r stateport.Run, _ apicontract.RunPatchArgs) (apicontract.RunPatch, error) {
		calls++
		if !a.Actor.CanTouchRepository(r.Repo) {
			t.Fatal("out-of-scope run reached native")
		}
		switch mode {
		case "revoked-during-page", "scope-changed-during-page":
			alterPatchActor(f, mode)
		}
		return apicontract.RunPatch{Patch: "private patch", Files: []string{"private-file"}, SHA256: "digest", NextByteOffset: new(int64(4))}, nil
	}
	switch mode {
	case "wrong-repository", "metrics":
		alterPatchActor(f, mode)
	case "unauthenticated":
		a.Actor = actor.Actor{}
	}
	call, err := f.s.PrepareRunPatch(t.Context(), a, apicontract.RunPatchArgs{ID: runID})
	if mode == "revoked-before-page" {
		alterPatchActor(f, mode)
	}
	got, err := execute(t.Context(), call, err)
	if mode != "allowed" {
		assertDeniedPatch(t, got, err)
		return
	}
	if err != nil || got.Patch != "private patch" || calls != 1 {
		t.Fatal("equal privilege refused", got, err, calls)
	}
	alterPatchActor(f, "revoked-before-page")
	next, e := f.s.PrepareRunPatch(t.Context(), a, apicontract.RunPatchArgs{ID: runID, SHA256: got.SHA256, ByteOffset: 4})
	denied, e := execute(t.Context(), next, e)
	assertDeniedPatch(t, denied, e)
	if calls != 1 {
		t.Fatal("revoked between pages reached native", calls)
	}
}
func assertDeniedPatch(t *testing.T, got apicontract.RunPatch, err error) {
	t.Helper()
	if err == nil || got.Patch != "" || len(got.Files) > 0 {
		t.Fatal("denied page disclosed content", got, err)
	}
}
func TestAssistPatchLeavesServiceStateUntouched(t *testing.T) {
	f := heldFixture(t)
	canary := "synthetic-body-canary-DO-NOT-PERSIST"
	seed, _ := f.store.Run(t.Context(), runID)
	seed.Origin.Assisted = true
	metadata := model.AssistPatch{State: "sealed", Digest: strings.Repeat("a", 64), Files: []string{"private-path"}, Size: int64(len(canary)), Version: 1}
	seed.Assistance = model.AssistHistory{Count: 1, Steps: []string{"build"}, Patch: metadata, Cycles: []model.AssistCycle{{Sequence: 1, Step: "build", Actor: "one", Outcome: "open", Patch: metadata}}}
	f.store.native.SeedRun(seed)
	before, _ := f.store.Run(t.Context(), runID)
	audits := f.store.native.Audits()
	f.holds.PatchFunc = func(context.Context, stateport.Run, apicontract.RunPatchArgs) (apicontract.RunPatch, error) {
		return apicontract.RunPatch{Patch: canary, Files: []string{"private-path"}, Available: true}, nil
	}
	f.store.WriteError = errors.New("read attempted a write")
	prior := f.store.native.Before
	f.store.native.Before = func(name string, write bool) error {
		if write {
			t.Fatalf("patch read attempted %s", name)
		}
		return prior(name, write)
	}
	call, err := f.s.PrepareRunPatch(t.Context(), workerCaller(), apicontract.RunPatchArgs{ID: runID})
	got, err := execute(t.Context(), call, err)
	if err != nil || got.Patch != canary {
		t.Fatal("patch read", got, err)
	}
	after, _ := f.store.Run(t.Context(), runID)
	if !reflect.DeepEqual(before, after) || !reflect.DeepEqual(audits, f.store.native.Audits()) {
		t.Fatal("read wrote patch or changed history")
	}
	page, err := f.store.native.Events(t.Context(), stateport.EventFilter{Limit: 100})
	raw, _ := json.Marshal(page)
	if err != nil || strings.Contains(string(raw), canary) || strings.Contains(string(raw), "private-path") {
		t.Fatal("patch entered events", err)
	}
	checkPatchNotInViews(t, f, canary)
}
func TestAssistDisplayCountStepsActors(t *testing.T) {
	f := heldFixture(t)
	for i, step := range []string{"build", "test", "build"} {
		r, _ := f.store.Run(t.Context(), runID)
		q := stateport.HoldAction{RunID: runID, Revision: r.Revision, Kind: "cycle", Step: step, NodeID: step, PodUID: "pod-" + step, Cycle: &stateport.AssistCycleChange{Operation: "resume", NativeUID: r.Origin.NativeUID(), Generation: int64(i + 1)}}
		if err := f.store.Assist(t.Context(), stateport.Action{Actor: []string{"one", "two", "three"}[i]}, q); err != nil {
			t.Fatal(err)
		}
	}
	checkAssistCycleDisplay(t, f)
	list, err := f.s.Service.PrepareRunList(t.Context(), workerCaller(), apicontract.RunListArgs{})
	page, err := execute(t.Context(), list, err)
	if err != nil || len(page.Runs) != 1 || page.Runs[0].AssistCount != 3 || len(page.Runs[0].AssistCycles) > 0 {
		t.Fatal("list summary", page, err)
	}
	r, _ := f.store.Run(t.Context(), runID)
	r.Status = stepmodel.RunPassed
	f.store.native.SeedRun(r)
	wait, err := f.s.PrepareRunWait(t.Context(), workerCaller(), apicontract.RunWaitArgs{ID: runID})
	result, err := execute(t.Context(), wait, err)
	if err != nil || result.Run.AssistCount != 3 || len(result.Run.AssistSteps) != 2 {
		t.Fatal("wait summary", result, err)
	}
}

func checkAssistCycleDisplay(t *testing.T, f *fixture) {
	t.Helper()
	call, err := f.s.PrepareRunGet(t.Context(), workerCaller(), apicontract.RunGetArgs{ID: runID, AssistLimit: 2})
	got, err := execute(t.Context(), call, err)
	if err != nil {
		t.Fatal(err)
	}
	assertAssistCyclePage(t, got)

	call, err = f.s.PrepareRunGet(t.Context(), workerCaller(), apicontract.RunGetArgs{ID: runID, AssistAfter: *got.NextAssistAfter})
	last, err := execute(t.Context(), call, err)
	if err != nil || len(last.AssistCycles) != 1 || last.AssistCycles[0].Actor != "three" || last.NextAssistAfter != nil {
		t.Fatal("cycle continuation", last, err)
	}
}

func assertAssistCyclePage(t *testing.T, got apicontract.RunRecord) {
	t.Helper()
	if got.AssistCount != 3 || !reflect.DeepEqual(got.AssistSteps, []string{"build", "test"}) || len(got.AssistCycles) != 2 || got.AssistCycles[0].Actor != "one" || got.AssistCycles[1].Actor != "two" || got.NextAssistAfter == nil {
		t.Fatal("cycle display lost attribution", got)
	}
}

func checkPatchNotInViews(t *testing.T, f *fixture, canary string) {
	t.Helper()
	read, e := f.s.PrepareRunGet(t.Context(), workerCaller(), apicontract.RunGetArgs{ID: runID})
	record, e := execute(t.Context(), read, e)
	data, _ := json.Marshal(record)
	if e != nil || strings.Contains(string(data), canary) || strings.Contains(string(data), "private-path") {
		t.Fatal("run_get leaked patch paths or body", e)
	}
	list, e := f.s.Service.PrepareRunList(t.Context(), workerCaller(), apicontract.RunListArgs{})
	views, e := execute(t.Context(), list, e)
	raw, _ := json.Marshal(views)
	if e != nil || strings.Contains(string(raw), canary) || strings.Contains(string(raw), "private-path") {
		t.Fatal("ordinary view leaked patch", e)
	}
}

func TestEndedPatchEqualPrivilegeOnly(t *testing.T) {
	for _, status := range []stepmodel.RunStatus{stepmodel.RunPassed, stepmodel.RunFailed, stepmodel.RunCancelled} {
		for _, mode := range []string{"allowed", "wrong-repository", "revoked-before-page", "revoked-during-page", "scope-changed-during-page", "metrics", "unauthenticated"} {
			t.Run(string(status)+"/"+mode, func(t *testing.T) { checkPatchAuthority(t, mode, status) })
		}
	}
}
