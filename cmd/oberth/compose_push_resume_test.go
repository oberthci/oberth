//go:build linux

package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/testwait"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestComposedOnePushResumesThroughArgo(t *testing.T) {
	f := composeFixture(t, composeBinary(t))
	f.prepareCommit(t)
	f.prepareAdministrator(t)
	cancel, done := f.run(t)
	defer cancel()
	f.checkStarting(t, done)
	f.waitStarted(t, done)
	f.bindClient(t)
	const ref = "refs/heads/fix"
	f.git.Git(t, f.git.Work, "push", "oberth", "HEAD:"+ref, "-o", "oberth.run=1", "-o", "oberth.assist=0")
	old := f.waitMatchingRun(t, func(r stateport.Run) bool { return r.Ref == ref && r.Origin.WorkflowUID != "" })
	f.deliverSource(t, old)
	client := f.argo.ArgoprojV1alpha1().Workflows(f.config.PipelineNamespace)
	watch, err := client.Watch(t.Context(), meta.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer watch.Stop()
	f.endNative(t, old, 1)
	f.waitMatchingRun(t, func(r stateport.Run) bool { return r.ID == old.ID && r.Status == stepmodel.RunFailed })
	// Wait on native events, not a timing window: recording releases the finalizer.
	ctx, stop := testwait.Context(t)
	defer stop()
	for {
		w, err := client.Get(ctx, old.Origin.WorkflowName, meta.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(w.Finalizers, nativebinding.RecordFinalizer) {
			break
		}
		select {
		case <-watch.ResultChan():
		case <-ctx.Done():
			t.Fatal("record finalizer not released", ctx.Err())
		}
	}
	f.git.Write(t, "fix.txt", []byte("fix\n"))
	commit := f.git.CommitFile(t, "fix failed step")
	output, err := f.pushResult(t, ref, "-o", "oberth.resume=1")
	if err != nil || !strings.Contains(output, "resumed; not evidence") {
		t.Fatal("one-push resume receipt", output, err)
	}
	checkComposedPushSuccessor(t, f, old, commit)
}

func checkComposedPushSuccessor(t *testing.T, f *composedFixture, old stateport.Run, commit string) {
	t.Helper()
	client := f.argo.ArgoprojV1alpha1().Workflows(f.config.PipelineNamespace)
	next := f.waitMatchingRun(t, func(r stateport.Run) bool { return r.Origin.ResumedFrom == old.ID })
	if !next.Origin.Assisted || next.Admission.CommitSHA != commit || next.Origin.NativeUID() != old.Origin.NativeUID() {
		t.Fatal("successor lost assisted identity", next.Origin)
	}
	checkComposedAlreadyResumedCLI(t, f, old, next)
	w, err := client.Get(t.Context(), old.Origin.WorkflowName, meta.GetOptions{})
	if err != nil || w.Labels[nativebinding.RunLabel] != next.ID || string(w.UID) != old.Origin.NativeUID() || w.Status.Phase.Completed() || !w.Status.FinishedAt.IsZero() {
		t.Fatal("Argo retry did not reuse Workflow", err)
	}
	list, err := client.List(t.Context(), meta.ListOptions{})
	if err != nil || len(list.Items) != 1 {
		t.Fatal("resume created a Workflow", len(list.Items), err)
	}
}
