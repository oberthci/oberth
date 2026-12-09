package main

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/argojob"
	argofake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestPublicHoldReleaseFinishesBeforeAcknowledgement(t *testing.T) {
	t.Parallel()
	f := newHeldStatusFixture(t)
	f.pickUp(t)
	holds, err := f.observed.LiveHolds(t.Context(), f.run)
	if err != nil || len(holds) != 1 {
		t.Fatal(holds, err)
	}
	pods := f.config.Pods.(*argofake.Pods)
	transport := pods.ExecFunc
	releases := 0
	pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if q.Command[1] != "release" {
			return transport(ctx, q)
		}
		generation, id := publicReleaseIdentity(q.Command)
		releases++
		if _, err := fmt.Fprintf(q.Err, `oberth-hold: {"t":"closed","generation":%s,"operation_id":%q}`, generation, id); err != nil {
			return err
		}
		phase := stepmodel.NativeFailed
		return f.svc.Finished(ctx, service.FinishedRun{RunID: f.run.ID, Status: stepmodel.RunFailed, NativePhase: &phase})
	}
	words := []string{"run", "hold", "release", "--id", f.run.ID, "--step", holds[0].Step, "--category", "infra"}
	out, diagnostic, code := runAgreementCLI(t, f, words)
	if code != 0 || releases != 1 {
		t.Fatalf("successful helper release: code=%d calls=%d out=%q diagnostic=%q", code, releases, out, diagnostic)
	}
}

func TestPublicHoldReleaseDuplicateAfterHoldDisappears(t *testing.T) {
	t.Parallel()
	f := newHeldStatusFixture(t)
	f.pickUp(t)
	holds, err := f.observed.LiveHolds(t.Context(), f.run)
	if err != nil || len(holds) != 1 {
		t.Fatal(holds, err)
	}
	pods := f.config.Pods.(*argofake.Pods)
	transport := pods.ExecFunc
	releases := 0
	pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if q.Command[1] != "release" {
			return transport(ctx, q)
		}
		generation, id := publicReleaseIdentity(q.Command)
		releases++
		_, err := fmt.Fprintf(q.Err, `oberth-hold: {"t":"closed","generation":%s,"operation_id":%q}`, generation, id)
		return err
	}
	words := []string{"run", "hold", "release", "--id", f.run.ID, "--step", holds[0].Step, "--category", "infra"}
	if _, diagnostic, code := runAgreementCLI(t, f, words); code != 0 {
		t.Fatal(code, diagnostic)
	}
	pods.Object.Status.ContainerStatuses = nil
	rows, err := f.observed.LiveHolds(t.Context(), f.run)
	if err != nil || len(rows) != 0 {
		t.Fatalf("released hold remained visible: rows=%v err=%v", rows, err)
	}
	out, diagnostic, code := runAgreementCLI(t, f, words)
	if code != 1 || releases != 1 || !strings.Contains(diagnostic, "hold already released") {
		t.Fatalf("duplicate lost release acknowledgement: code=%d calls=%d out=%q diagnostic=%q", code, releases, out, diagnostic)
	}
}

func TestPublicHoldReleaseDuplicateAfterTerminalCompletion(t *testing.T) {
	t.Parallel()
	f := newHeldStatusFixture(t)
	f.pickUp(t)
	holds, err := f.observed.LiveHolds(t.Context(), f.run)
	if err != nil || len(holds) != 1 {
		t.Fatal(holds, err)
	}
	pods := f.config.Pods.(*argofake.Pods)
	transport := pods.ExecFunc
	releases := 0
	pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if q.Command[1] != "release" {
			return transport(ctx, q)
		}
		generation, id := publicReleaseIdentity(q.Command)
		releases++
		if _, err := fmt.Fprintf(q.Err, `oberth-hold: {"t":"closed","generation":%s,"operation_id":%q}`, generation, id); err != nil {
			return err
		}
		phase := stepmodel.NativeFailed
		return f.svc.Finished(ctx, service.FinishedRun{RunID: f.run.ID, Status: stepmodel.RunFailed, NativePhase: &phase})
	}
	words := []string{"run", "hold", "release", "--id", f.run.ID, "--step", holds[0].Step, "--category", "infra"}
	out, diagnostic, code := runAgreementCLI(t, f, words)
	if code != 0 || releases != 1 {
		t.Fatalf("successful helper release: code=%d calls=%d out=%q diagnostic=%q", code, releases, out, diagnostic)
	}
	out, diagnostic, code = runAgreementCLI(t, f, words)
	if code != 1 || releases != 1 || !strings.Contains(diagnostic, "hold already released") {
		t.Fatalf("terminal duplicate lost acknowledgement: code=%d calls=%d out=%q diagnostic=%q", code, releases, out, diagnostic)
	}

}
