package app_test

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/app/fake"
	"github.com/oberthci/oberth/internal/argojob"
	nativefake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
	"github.com/oberthci/oberth/internal/testwait"
)

// The child serves the real push admission/delivery boundary, with SQLite and
// a blocked native port. Kill it only after the client receives acceptance.
func TestAcceptedPushSurvivesProcessKillBeforeWorkflowCreation(t *testing.T) {
	if path := os.Getenv("OBERTH_PUSH_CRASH_DATABASE"); path != "" {
		servePushUntilKilled(t, path)
		return
	}
	path := baselineDatabase.Path(t)
	killAcceptedPush(t, path)
	f := newFixture(t)
	f.runs.Store = openPushCrashStore(t, path)
	before, err := f.runs.Run(t.Context(), "r1")
	if err != nil || before.Status != "queued" || before.Origin.WorkflowUID != "" {
		t.Fatal("acceptance was not durable before the kill", before.RunSummary, err)
	}
	native := &nativefake.Workflows{}
	executor := argojob.New(argojob.Config{Runs: f.runs.Store, Workflows: native})
	t.Cleanup(executor.Shutdown)
	f.native = fake.Native{CreateFunc: executor.Create, FindFunc: executor.Find, StopFunc: executor.Stop, TerminateFunc: executor.Terminate,
		BindFunc: func(context.Context, nativebinding.RunBinding) error { return nil }}
	create := f.native.CreateFunc
	f.native.CreateFunc = func(ctx context.Context, p *admissioncontract.PreparedAdmission) (nativebinding.RunBinding, error) {
		f.creates.Add(1)
		if !reflect.DeepEqual(p.View(), before.Admission) {
			t.Error("restart changed the stored admission")
		}
		return create(ctx, p)
	}
	// No fresh source, policy or identity evidence may be read on recovery.
	f.source.Read = nil
	f.authority.LoadFunc = nil
	for range 2 {
		recoverAcceptedPush(t, f)
	}
	assertRecoveredPush(t, f, native)
}

func openPushCrashStore(t *testing.T, path string) *store.Store {
	t.Helper()
	db, err := store.Open(t.Context(), path, realStoreOptions())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func servePushUntilKilled(t *testing.T, path string) {
	t.Helper()
	f := newFixture(t)
	f.runs.Store = openPushCrashStore(t, path)
	a := stateport.Action{Actor: request().Actor.Identity}
	if err := f.runs.RegisterUpstream(t.Context(), a, stateport.Upstream{Name: "origin", Org: "team", Kind: "git", BaseURL: "https://oberth.ci", KeyName: "source"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.runs.RegisterRepository(t.Context(), a, request().Repository); err != nil {
		t.Fatal(err)
	}
	entered := make(chan struct{})
	f.native.CreateFunc = func(ctx context.Context, _ *admissioncontract.PreparedAdmission) (nativebinding.RunBinding, error) {
		close(entered)
		<-ctx.Done()
		return nativebinding.RunBinding{}, ctx.Err()
	}
	if os.Getenv("OBERTH_PUSH_CRASH_AFTER_CLAIM") == "1" {
		executor := argojob.New(argojob.Config{Runs: &claimCrashBarrier{Store: f.runs.Store, entered: entered}, Workflows: &nativefake.Workflows{}})
		t.Cleanup(executor.Shutdown)
		f.native.CreateFunc = executor.Create
	}
	f.d.Deadline = func(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
		ctx, cancel := context.WithCancel(ctx)
		if d == 10*time.Second {
			cancel() // Expire only feedback, without a wall-clock wait.
		}
		return ctx, cancel
	}
	s := f.new(t)
	r := f.gate(t, s)
	out, err := s.Deliver(t.Context(), r)
	if err != nil || out.Outcomes[0].State != "accepted" {
		t.Fatal("push was not accepted", out, err)
	}
	<-entered
	fmt.Println("push accepted; native creation blocked")
	<-t.Context().Done()
}

func killAcceptedPush(t *testing.T, path string, afterClaim ...bool) {
	t.Helper()
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := testwait.Context(t)
	t.Cleanup(cancel)
	child := exec.CommandContext(ctx, binary, "-test.run=^TestAcceptedPushSurvivesProcessKillBeforeWorkflowCreation$")
	// The killed child cannot run its own fixture cleanup.
	scratch := t.TempDir()
	child.Env = append(os.Environ(), "OBERTH_PUSH_CRASH_DATABASE="+path, "TMPDIR="+scratch, "GOTMPDIR="+scratch)
	if len(afterClaim) != 0 {
		child.Env = append(child.Env, "OBERTH_PUSH_CRASH_AFTER_CLAIM=1")
	}
	output, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	child.Stderr = os.Stderr
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	waited := false
	t.Cleanup(func() {
		_ = child.Process.Kill()
		if !waited {
			_ = child.Wait()
		}
	})
	lines := bufio.NewScanner(output)
	if !lines.Scan() || lines.Text() != "push accepted; native creation blocked" {
		t.Fatal("child did not reach the crash boundary", lines.Text(), lines.Err())
	}
	if err := child.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	err = child.Wait()
	waited = true
	if err == nil {
		t.Fatal("child was not killed")
	}
}

func recoverAcceptedPush(t *testing.T, f *fixture) {
	t.Helper()
	s := f.new(t)
	if err := s.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	row, readErr := f.runs.Run(t.Context(), "r1")
	t.Logf("after startup: status=%s reason=%q uid=%q", row.Status, row.DisplayReason, row.Origin.WorkflowUID)
	if readErr != nil {
		t.Fatal(readErr)
	}
	out, err := s.Deliver(t.Context(), app.Receive{ID: "receive1"})
	if err != nil || len(out.Outcomes) != 1 || out.Outcomes[0].State != "started" {
		t.Fatal("restart failed the accepted push", out, err)
	}
}

func assertRecoveredPush(t *testing.T, f *fixture, native *nativefake.Workflows) {
	t.Helper()
	after, err := f.runs.Run(t.Context(), "r1")
	if err != nil || after.Status != "queued" || after.Origin.WorkflowUID == "" || f.creates.Load() != 1 || native.Posts != 1 || f.prepares.Load() != 0 {
		t.Fatal("restart did not submit exactly once", after.RunSummary, f.creates.Load(), err)
	}
}

// Stop only after SQLite has committed the reservation and before Executor can POST.
type claimCrashBarrier struct {
	*store.Store
	entered chan struct{}
}

func (r *claimCrashBarrier) ClaimWorkflowCreate(ctx context.Context, id string) (bool, error) {
	won, err := r.Store.ClaimWorkflowCreate(ctx, id)
	if won && err == nil {
		close(r.entered)
		<-ctx.Done()
	}
	return won, err
}

func TestAcceptedPushKillAfterCreateClaimIsExplicitlyUnresolved(t *testing.T) {
	path := baselineDatabase.Path(t)
	killAcceptedPush(t, path, true)
	f := newFixture(t)
	f.runs.Store = openPushCrashStore(t, path)
	row, err := f.runs.Run(t.Context(), "r1")
	landedOK(t, err)
	if row.Origin.WorkflowName == "" {
		t.Fatal("child did not commit the claim")
	}
	native := &nativefake.Workflows{}
	executor := newTestExecutor(t, argojob.Config{Runs: f.runs.Store, Workflows: native})
	f.d.Native = executor
	for range 2 {
		srv, err := app.New(f.d)
		landedOK(t, err)
		err = srv.Recover(t.Context())
		if err == nil || !strings.Contains(err.Error(), "Inspect this run's fixed Workflow") || !strings.Contains(err.Error(), row.Origin.WorkflowName) || !strings.Contains(err.Error(), row.ID) {
			t.Fatal("interrupted dispatch disappeared", err)
		}
		landedOK(t, srv.Close(t.Context()))
	}
	row, err = f.runs.Run(t.Context(), "r1")
	landedOK(t, err)
	if native.Posts != 0 || native.Gets != 2 || row.Status != "queued" || row.Origin.WorkflowUID != "" || row.FinishedAt != nil {
		t.Fatal("recovery reposted or abandoned unknown dispatch", native.Posts, native.Gets, row)
	}
}
