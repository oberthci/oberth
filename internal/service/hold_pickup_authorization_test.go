package service_test

import (
	"context"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	ports "github.com/oberthci/oberth/internal/service/contracttest"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestPickupRechecksExecAuthorizationBeforeWriting(t *testing.T) {
	for _, kind := range []string{"list", "log"} {
		for _, change := range []string{"revoked", "scope", "default hold"} {
			t.Run(kind+"/"+change, func(t *testing.T) { checkPickupExecAuthority(t, kind, change) })
		}
	}
}

func checkPickupExecAuthority(t *testing.T, kind, change string) {
	t.Helper()
	f, _ := pickupReadFixture(t)
	pickups := 0
	holds := f.c.Holds.(ports.HoldExecFuncs)
	holds.PickupFunc = func(context.Context, stateport.Run, model.LiveHold, *int64) (time.Time, error) {
		pickups++
		return time.Time{}, nil
	}
	f.c.Holds = holds
	changed := false
	f.c.Authority = ports.AuthorityFuncs{CurrentFunc: f.store.Current, KeyPolicyFunc: func(ctx context.Context, a actor.Actor) (service.KeyPolicy, error) {
		policy, err := f.store.KeyPolicy(ctx, a)
		if !changed {
			changed = true
			if changeErr := changePickupAuthority(ctx, f, a, change); changeErr != nil {
				return policy, changeErr
			}
		}
		return policy, err
	}}
	f.restart(t)
	if err := readPickup(t, f, kind); err != nil {
		t.Fatal("pickup authorization failed the visible read", err)
	}
	if kind == "list" {
		assertPassiveListAuthority(t, f, changed, pickups)
		return
	}
	if !changed {
		t.Fatal("authorization change was not exercised")
	}
	if f.store.Calls()["Assist"] != 0 || pickups != 0 {
		t.Fatal("caller without exec authority recorded pickup", f.store.Calls())
	}
	r, err := f.store.Run(t.Context(), runID)
	if err != nil || r.Assistance.Count != 0 || r.Origin.Assisted {
		t.Fatal("refused pickup marked assistance", r, err)
	}
	if _, err := f.s.PrepareRunHoldExec(t.Context(), workerCaller(), apicontract.RunHoldExecArgs{ID: runID, Argv: []string{"true"}}); err == nil {
		t.Fatal("fixture still permits hold execution")
	}
}

func changePickupAuthority(ctx context.Context, f *fixture, a actor.Actor, change string) error {
	switch change {
	case "revoked":
		delete(f.store.Actors, a.Fingerprint)
	case "scope":
		a.Scope = []string{"other"}
		f.store.Actors[a.Fingerprint] = a
	case "default hold":
		r, err := f.store.Run(ctx, runID)
		if err != nil {
			return err
		}
		r.Origin.AssistDefault, r.Origin.Actor = true, "another-pusher"
		f.store.native.SeedRun(r)
	}
	return nil
}

func assertPassiveListAuthority(t *testing.T, f *fixture, changed bool, pickups int) {
	t.Helper()
	if changed || pickups != 0 || f.store.Calls()["Assist"] != 0 {
		t.Fatal("passive list checked pickup authority or wrote assistance")
	}
}
