package main

import (
	"context"
	"fmt"
	"testing"
	"testing/synctest"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	argofake "github.com/oberthci/oberth/internal/argojob/fake"
)

func TestMCPReleasedHoldRetainsNativeSnapshotWithoutReoffering(t *testing.T) {
	seed := newHeldStatusFixture(t)
	seed.pickUp(t)
	pods := seed.config.Pods.(*argofake.Pods)
	previous := pods.ExecFunc
	releases := 0
	pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if len(q.Command) > 1 && q.Command[1] == "release" {
			releases++
			generation, id := publicReleaseIdentity(q.Command)
			_, err := fmt.Fprintf(q.Err, `oberth-hold: {"t":"closed","generation":%s,"operation_id":%q}`, generation, id)
			return err
		}
		return previous(ctx, q)
	}
	synctest.Test(t, func(t *testing.T) { checkNativeReleasedSnapshot(t, seed, &releases) })
}

func checkNativeReleasedSnapshot(t *testing.T, seed *heldStatusFixture, releases *int) {
	t.Helper()

	f := frozenRefusalStatus(t, seed)
	call := directHeldWaitCaller(t, f, "mcp")
	q := apicontract.RunWaitArgs{ID: f.run.ID, Until: "held", TimeoutS: 1}
	first := call(q)
	if len(first.HeldNotices) != 1 {
		t.Fatal(first)
	}
	q.AfterHolds, q.HoldEndCursor = first.AfterHolds, first.HoldEndCursor
	done := make(chan apicontract.WaitResult, 1)
	go func() { done <- call(q) }()
	synctest.Wait()
	if len(done) != 0 {
		t.Fatal("wait returned before release")
	}
	release, err := f.svc.PrepareRunHoldRelease(t.Context(), refusalCaller(f), apicontract.RunHoldReleaseArgs{ID: f.run.ID, Step: "build", Category: "other", Reason: "source change"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = release(t.Context()); err != nil {
		t.Fatal(err)
	}
	ended := <-done
	if *releases != 1 || len(ended.HoldEnds) != 1 || len(ended.HeldNotices) != 0 {
		t.Fatal(*releases, ended)
	}
	rows, err := f.published().LiveHolds(t.Context(), f.run)
	if err != nil || len(rows) != 1 || rows[0].Generation != first.HeldNotices[0].Generation {
		t.Fatal("native snapshot must remain stale", rows, err)
	}
	checkReleasedHistoryList(t, f, first.HeldNotices[0].Generation)
	q.AfterHolds, q.HoldEndCursor = ended.AfterHolds, ended.HoldEndCursor
	requireQuietEndContinuation(t, call, q)
}

func checkReleasedHistoryList(t *testing.T, f *heldStatusFixture, generation int64) {
	t.Helper()
	listed, err := f.svc.PrepareRunHoldList(t.Context(), refusalCaller(f), apicontract.RunHoldListArgs{ID: f.run.ID})
	if err != nil {
		t.Fatal(err)
	}
	history, err := listed(t.Context())
	if err != nil || len(history.Holds) != 0 || len(history.HoldEnds) != 1 || history.HoldEnds[0].Outcome != "released" || history.HoldEnds[0].Generation != generation {
		t.Fatal("list lost released native generation", history, err)
	}
}
