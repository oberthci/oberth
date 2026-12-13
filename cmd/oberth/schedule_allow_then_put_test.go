//go:build linux

package main

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
)

func TestComposedScheduleAdmittedAfterAllowThenPut(t *testing.T) {
	f := composeFixture(t, composeBinary(t))
	f.secretBackend(t)
	f.prepareSecretCommit(t)
	doc := f.git.Git(t, f.git.Work, "show", "HEAD:.oberth/build.yaml")
	f.prepareScheduledDocument(t, doc)
	f.prepareAdministrator(t)
	cancel, done := f.run(t)
	defer cancel()
	f.checkStarting(t, done)
	f.waitStarted(t, done)
	remote := f.administratorClient(t)
	g := apicontract.AccessAllowArgs{Repo: gittest.Repository, Workflow: ".oberth/build.yaml", Step: "build", Secret: "registry/key"}
	if err := remote.Invoke(t.Context(), "access_allow", g, nil); err != nil {
		t.Log("allow:", err)
	}
	t.Log("admitted after allow:", f.scheduleAdmitted(t, "nightly"))
	if _, err := remote.PutSecret(t.Context(), apicontract.SecretPutArgs{Repo: g.Repo, Workflow: g.Workflow, Step: g.Step, Secret: g.Secret}, []byte("fixture-secret")); err != nil {
		t.Fatal(err)
	}
	ok := false
	for i := 0; i < 50 && !ok; i++ {
		ok = f.scheduleAdmitted(t, "nightly")
		time.Sleep(100 * time.Millisecond) //nolint:forbidigo // Poll the live composed server after readiness.
	}
	app, out, _ := f.revokeApplication(t)
	app.run(t.Context(), []string{"schedule", "list", "--repo", gittest.Repository})
	t.Log("admitted 5 s after put:", ok, "\n"+out.String())
	if !ok {
		// Control: with the value stored, any later sync of the repository admits it.
		g.Secret = "registry/other"
		if err := remote.Invoke(t.Context(), "access_allow", g, nil); err != nil {
			t.Log("second allow:", err)
		}
		t.Log("admitted after an unrelated grant forced a sync:", f.scheduleAdmitted(t, "nightly"))
		t.Fatal("schedule stays refused after allow+put")
	}
}
