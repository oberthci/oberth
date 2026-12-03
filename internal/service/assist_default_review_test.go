package service_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestDefaultOfferHoldControlRequiresPusherOrAdmin(t *testing.T) {
	for _, offer := range []bool{false, true} {
		for _, who := range []string{"pusher", "other", "admin"} {
			for _, action := range []string{"exec", "resume", "abandon", "patch"} {
				t.Run(fmt.Sprintf("default=%t/%s/%s", offer, who, action), func(t *testing.T) {
					checkDefaultHoldActor(t, offer, who, action)
				})
			}
		}
	}
}

func checkDefaultHoldActor(t *testing.T, offer bool, who, action string) {
	t.Helper()
	f := heldFixture(t)
	r, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	r.Origin.AssistDefault = offer
	f.store.native.SeedRun(r)
	a := caller()
	if who == "admin" {
		a = admin()
	}
	if who == "other" {
		a.Identity = "other"
		a.Fingerprint = "other"
		f.store.Actors[a.Fingerprint] = a
		f.store.Policies[a.Fingerprint] = service.KeyPolicy{Agent: true}
	}
	effects := 0
	f.holds.Execute = func(context.Context, stateport.Run, model.LiveHold, apicontract.RunHoldExecArgs) (apicontract.ExecResult, error) {
		effects++
		return apicontract.ExecResult{}, nil
	}
	f.holds.Stop = func(context.Context, stateport.Run, model.LiveHold) error { effects++; return nil }
	f.holds.ResumeFunc = func(context.Context, stateport.Run, model.LiveHold, service.HoldResumption) error {
		effects++
		return nil
	}
	f.holds.PatchFunc = func(context.Context, stateport.Run, apicontract.RunPatchArgs) (apicontract.RunPatch, error) {
		effects++
		return apicontract.RunPatch{Patch: "private patch"}, nil
	}
	err = controlDefaultHold(t, f, a, action)
	if offer && who == "other" {
		checkDefaultHoldRefusal(t, err)
		if effects != 0 {
			t.Fatal("refused actor dispatched control")
		}
	} else if err != nil || effects != 1 {
		t.Fatal("authorized hold action refused", effects, err)
	}
}

func checkDefaultHoldRefusal(t *testing.T, err error) {
	t.Helper()
	requireCode(t, err, publicerr.Forbidden)
	p := publicerr.Classify(err)
	if p.Reason() != "Default holds require the pusher or an administrator." || p.Remedy() != "Ask the run's pusher or an installation administrator to inspect, resume, release or read its patch." {
		t.Fatal("default hold refusal lost its ownership rule", err)
	}
	if publicerr.CheckMessage(p.Reason(), 80) != nil || publicerr.CheckMessage(p.Remedy(), 120) != nil {
		t.Fatal("ownership refusal exceeds display bounds", err)
	}
}

func controlDefaultHold(t *testing.T, f *fixture, a actor.Actor, action string) error {
	t.Helper()
	c := apicontract.Caller{Actor: a}
	switch action {
	case "exec":
		call, err := f.s.PrepareRunHoldExec(t.Context(), c, apicontract.RunHoldExecArgs{ID: runID, Argv: []string{"true"}})
		_, err = execute(t.Context(), call, err)
		return err
	case "patch":
		call, err := f.s.PrepareRunPatch(t.Context(), c, apicontract.RunPatchArgs{ID: runID})
		_, err = execute(t.Context(), call, err)
		return err
	case "resume":
		call, err := f.s.PrepareRunResume(t.Context(), c, apicontract.RunResumeArgs{ID: runID, Step: "build", PodUID: fixtureHold(runID).PodUID, HoldGeneration: 1})
		_, err = execute(t.Context(), call, err)
		return err
	default:
		call, err := f.s.PrepareRunHoldAbandon(t.Context(), c, apicontract.RunHoldAbandonArgs{ID: runID})
		_, err = execute(t.Context(), call, err)
		return err
	}
}
