package main

import (
	"context"
	"io"
	"os"
	"sync/atomic"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/stateport"
)

type releaseAcceptFailure struct {
	app.Service
	reject atomic.Bool
}

func (s *releaseAcceptFailure) Accept(ctx context.Context, b stateport.BatchAcceptance) (stateport.AcceptanceResult, error) {
	if s.reject.Load() {
		return stateport.AcceptanceResult{}, io.ErrClosedPipe
	}
	return s.Service.Accept(ctx, b)
}

func TestComposedConversionCannotOvertakePendingReleaseReceive(t *testing.T) {
	f := composeFixture(t, composeBinary(t))
	commit := f.prepareCommit(t)
	f.prepareAdministrator(t)
	cancel, done := f.run(t)
	defer cancel()
	f.checkStarting(t, done)
	f.waitStarted(t, done)
	f.bindClient(t)
	old, _ := f.failedCISuffixRun(t, commit, "v1.2.3-r10")
	f.releaseBuild(t, "refs/heads/retested", true)
	pending := f.pendingReleaseAcceptance(t)
	who := f.joinedActor(t)
	who.Admin = true
	call, err := f.owners.service.PrepareRunRerun(t.Context(), apicontract.Caller{Actor: who}, apicontract.RunRerunArgs{ID: old.ID})
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := call(t.Context())
	if err != nil {
		t.Fatal("conversion did not recover pending release", err)
	}
	lower, err := f.owners.c.store.AcceptedRuns(t.Context(), pending)
	if err != nil || len(lower) != 1 {
		t.Fatal("conversion overtook pending release", lower, err)
	}
	higher, err := f.owners.c.store.Run(t.Context(), receipt.ID)
	if err != nil || !lower[0].Release || !higher.Release || lower[0].Sequence >= higher.Sequence {
		t.Fatal("release conversion accepted before receive recovery", lower, higher, err)
	}
	if _, err := f.owners.cache.PendingReceive(t.Context(), gittest.Repository); !os.IsNotExist(err) {
		t.Fatal("recovered receive record was not completed", err)
	}
	if err := f.owners.cache.RetryReceive(t.Context(), gittest.Repository, f.owners.deliver); err != nil {
		t.Fatal(err)
	}
	f.assertRecoveredNativeReleases(t)
}

func (f *composedFixture) pendingReleaseAcceptance(t *testing.T) string {
	t.Helper()
	deps := f.owners.wiringDeps(t.Context())
	failure := &releaseAcceptFailure{Service: deps.Service}
	deps.Service = failure
	wiring, err := app.New(deps)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = wiring.Close(context.Background()) })
	f.owners.wiring = wiring
	failure.reject.Store(true)
	if output, err := f.pushResult(t, "refs/tags/v1.2.3-r2"); err == nil {
		t.Fatal("receive acceptance did not fail", output)
	}
	pending, err := f.owners.cache.PendingReceive(t.Context(), gittest.Repository)
	if err != nil || pending.State != "ready" || len(pending.Event.Updates) != 1 {
		t.Fatal("fixture did not retain approved receive", pending, err)
	}
	if runs, err := f.owners.c.store.AcceptedRuns(t.Context(), pending.Event.ID); err == nil || len(runs) != 0 {
		t.Fatal("pending receive already created work", runs, err)
	}
	failure.reject.Store(false)
	return pending.Event.ID
}

func (f *composedFixture) assertRecoveredNativeReleases(t *testing.T) {
	t.Helper()
	rows, err := f.owners.c.store.Runs(t.Context(), stateport.RunFilter{Repositories: []string{gittest.Repository}, Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	releases := 0
	for _, row := range rows {
		if row.Release {
			releases++
			run, err := f.owners.c.store.Run(t.Context(), row.ID)
			if err != nil || run.Origin.WorkflowUID == "" {
				t.Fatal("recovered release has no native work", run, err)
			}
		}
	}
	if releases != 2 {
		t.Fatal("receive replay duplicated release work", releases)
	}
}
