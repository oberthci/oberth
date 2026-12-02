package main

import (
	"context"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// ciTagService supplies the CI-only classification recorded before suffix
// releases were recognized; admission, storage and receive remain real.
type ciTagService struct{ app.Service }

func (s ciTagService) Decide(ctx context.Context, u service.RefUpdate) (service.Decision, error) {
	d, err := s.Service.Decide(ctx, u)
	d.Release = false
	return d, err
}

func TestComposedFailedCITagConversionDeliversBeforeExecution(t *testing.T) {
	f := composeFixture(t, composeBinary(t))
	commit := f.prepareCommit(t)
	f.prepareAdministrator(t)
	cancel, done := f.run(t)
	defer cancel()
	f.checkStarting(t, done)
	f.waitStarted(t, done)
	f.bindClient(t)

	const tag = "refs/tags/v1.2.3-r1"
	old, object := f.failedCISuffixRun(t, commit, "v1.2.3-r1")
	f.releaseBuild(t, "refs/heads/retested", true)
	if output := f.git.Git(t, f.git.Bare, "for-each-ref", "--format=%(objectname)", tag); output != "" {
		t.Fatal("failed CI unexpectedly delivered its tag", output)
	}
	who := f.joinedActor(t)
	who.Admin = true
	call, err := f.owners.service.PrepareRunRerun(t.Context(), apicontract.Caller{Actor: who}, apicontract.RunRerunArgs{ID: old.ID})
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := call(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	run, err := f.owners.c.store.Run(t.Context(), receipt.ID)
	if err != nil || !run.Release || run.Origin.RerunOf != old.ID || run.Origin.WorkflowUID == "" {
		t.Fatal("failed CI did not become an executing release", run, err)
	}
	if got := f.git.Git(t, f.git.Bare, "rev-parse", tag); got != object {
		t.Fatal("conversion did not deliver the exact annotated tag", got, object)
	}
	f.assertReleaseParameters(t, run, admissioncontract.ReleaseFacts{Version: "v1.2.3-r1", TestedCommit: commit, DefaultCommit: commit, BuildStatus: "passed"}.Parameters())
	if run.Repo != gittest.Repository {
		t.Fatal("conversion changed repository", run.Repo)
	}
}

func (f *composedFixture) failedCISuffixRun(t *testing.T, commit, version string) (stateport.Run, string) {
	t.Helper()
	current := f.owners.wiring
	deps := f.owners.wiringDeps(t.Context())
	deps.Service = ciTagService{deps.Service}
	oldWiring, err := app.New(deps)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = oldWiring.Close(context.Background()) })
	f.owners.wiring = oldWiring
	defer func() { f.owners.wiring = current }()
	tag := "refs/tags/" + version
	f.git.Git(t, f.git.Work, "tag", "-a", version, "-m", "packaging revision", commit)
	object := f.git.Git(t, f.git.Work, "rev-parse", tag)
	f.git.Git(t, f.git.Work, "push", "oberth", tag)
	old := f.waitMatchingRun(t, func(r stateport.Run) bool { return r.Ref == tag && r.Origin.WorkflowUID != "" })
	if old.Release {
		t.Fatal("fixture did not record an old CI-only run")
	}
	f.deliverSource(t, old)
	client := f.argo.ArgoprojV1alpha1().Workflows(f.config.PipelineNamespace)
	w, err := client.Get(t.Context(), old.Origin.WorkflowName, meta.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	w.Status.Phase, w.Status.FinishedAt = wf.WorkflowFailed, meta.NewTime(f.clock.Now())
	if _, err := client.Update(t.Context(), w, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	failed := f.waitMatchingRun(t, func(r stateport.Run) bool { return r.ID == old.ID && r.Status == stepmodel.RunFailed })
	return failed, object
}
