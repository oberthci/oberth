//go:build linux

package main

import (
	"os/exec"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/testwait"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestComposedBranchDeletionStopsWorkflow(t *testing.T) {
	for _, running := range []bool{false, true} {
		t.Run(map[bool]string{false: "queued", true: "running"}[running], func(t *testing.T) {
			f := composeFixture(t, composeBinary(t))
			f.prepareCommit(t)
			f.prepareAdministrator(t)
			cancel, done := f.run(t)
			defer cancel()
			f.checkStarting(t, done)
			f.waitStarted(t, done)
			f.bindClient(t)
			if out, err := f.pushResult(t, "refs/heads/to-delete", "-o", "oberth.run=1"); err != nil {
				t.Fatal(out, err)
			}
			run := f.waitRun(t, func(r stateport.Run) bool { return r.Origin.WorkflowUID != "" })
			if running {
				f.startCancellationRun(t, run)
			}
			command := exec.CommandContext(t.Context(), f.git.Binary, "-C", f.git.Work, "push", "oberth", ":refs/heads/to-delete")
			command.Env = []string{"PATH=/usr/bin:/bin", "HOME=/nonexistent", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}
			if out, err := command.CombinedOutput(); err != nil || !strings.Contains(string(out), "deleted") {
				t.Fatal("deletion push failed", string(out), err)
			}
			f.waitDeletedStop(t, run, running)
			latest, err := f.owners.c.store.Run(t.Context(), run.ID)
			if err != nil || latest.Status != stepmodel.RunCancelled || latest.DisplayReason != stateport.ReasonBranchDeleted {
				t.Fatal("deletion lost its cancellation verdict", latest, err)
			}
		})
	}
}

func (f *composedFixture) waitDeletedStop(t *testing.T, run stateport.Run, running bool) {
	t.Helper()
	want := wf.ShutdownStrategyTerminate
	if running {
		want = wf.ShutdownStrategyStop
	}
	ctx, cancel := testwait.Context(t)
	defer cancel()
	changes, err := f.argo.ArgoprojV1alpha1().Workflows(f.config.PipelineNamespace).Watch(ctx, meta.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer changes.Stop()
	for ctx.Err() == nil {
		if f.nativeWorkflow(t, run).Spec.Shutdown == want {
			return
		}
		select {
		case <-changes.ResultChan():
		case <-ctx.Done():
		}
	}
	t.Fatal("deleted branch left its Workflow alive", ctx.Err())
}
