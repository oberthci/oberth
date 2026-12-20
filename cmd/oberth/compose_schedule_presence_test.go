//go:build linux

package main

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestComposedSecretWritesKeepScheduleActive(t *testing.T) {
	f := composeFixture(t, composeBinary(t))
	f.secretBackend(t)
	f.prepareSecretCommit(t)
	document := f.git.Git(t, f.git.Work, "show", "HEAD:.oberth/build.yaml")
	commit := f.prepareScheduledDocument(t, document)
	f.prepareAdministrator(t)
	cancel, done := f.run(t)
	f.checkStarting(t, done)
	f.waitStarted(t, done)

	// CLI put alone grants first, when no value exists yet.
	f.writeSecretThroughCLI(t)
	f.assertSecretScheduleActive(t, commit)
	f.regrantScheduledSecret(t, commit)
	f.revokeScheduledSecret(t)
	f.writeSecretThroughCLI(t)
	f.assertSecretScheduleActive(t, commit)

	// Lose the values without revoking their grant, then restart the server.
	page := f.scheduledSecretPresence(t, "present")
	for _, check := range page.Grants[0].Presence {
		if err := f.owners.c.storeWriter.Delete(t.Context(), check.Name, "registry/key"); err != nil {
			t.Fatal(err)
		}
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	f.restartChannels(t)
	_, restarted := f.run(t)
	f.checkStarting(t, restarted)
	f.waitStarted(t, restarted)
	f.assertSecretScheduleActive(t, commit)
	f.assertScheduledSecretCheck(t)
	f.failScheduledMissingSecret(t, commit)
}

func (f *composedFixture) assertSecretScheduleActive(t *testing.T, commit string) {
	t.Helper()
	parent := f.scheduledParent(t, commit)
	if parent.Spec.Suspend {
		t.Fatal("secret presence suspended the schedule")
	}
	f.assertScheduleCLI(t, new(false))
	var page apicontract.SchedulePage
	if err := f.administratorClient(t).Invoke(t.Context(), "schedule_list", apicontract.ScheduleListArgs{Repo: gittest.Repository}, &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Schedules) != 1 || page.Schedules[0].Paused || page.Schedules[0].DisplayReason != "" || page.Schedules[0].Detail != "" {
		t.Fatal("active schedule retained a presence refusal", page)
	}
}

func (f *composedFixture) revokeScheduledSecret(t *testing.T) {
	t.Helper()
	q := apicontract.AccessRevokeArgs{Repo: gittest.Repository, Workflow: ".oberth/build.yaml", Step: "build", Secret: "registry/key"}
	if err := f.administratorClient(t).Invoke(t.Context(), "access_revoke", q, nil); err != nil {
		t.Fatal(err)
	}
}

func (f *composedFixture) regrantScheduledSecret(t *testing.T, commit string) {
	t.Helper()
	f.revokeScheduledSecret(t)
	remote := f.administratorClient(t)
	q := apicontract.AccessAllowArgs{Repo: gittest.Repository, Workflow: ".oberth/build.yaml", Step: "build", Secret: "registry/key"}
	if err := remote.Invoke(t.Context(), "access_allow", q, nil); err != nil {
		t.Fatal(err)
	}
	f.assertSecretScheduleActive(t, commit)
	f.assertScheduledSecretCheck(t)
	if _, err := remote.PutSecret(t.Context(), apicontract.SecretPutArgs{Repo: q.Repo, Workflow: q.Workflow, Step: q.Step, Secret: q.Secret}, []byte("fixture-secret")); err != nil {
		t.Fatal(err)
	}
	f.assertSecretScheduleActive(t, commit)
}

func (f *composedFixture) scheduledSecretPresence(t *testing.T, state string) apicontract.GrantPage {
	t.Helper()
	var page apicontract.GrantPage
	if err := f.administratorClient(t).Invoke(t.Context(), "access_list", apicontract.AccessListArgs{Repo: gittest.Repository}, &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Grants) != 1 || len(page.Grants[0].Presence) != 2 {
		t.Fatal("stored secret accounts disappeared", page)
	}
	for _, check := range page.Grants[0].Presence {
		if check.State != state {
			t.Fatal("access list lost secret presence", check, state)
		}
	}
	return page
}

func (f *composedFixture) assertScheduledSecretCheck(t *testing.T) {
	t.Helper()
	f.scheduledSecretPresence(t, "missing")
	app, out, diagnostic := f.revokeApplication(t)
	code := app.run(t.Context(), []string{"check", "main", "--repo", gittest.Repository, "-o", "json"})
	var result apicontract.RunCheckResult
	if err := json.Unmarshal(out.Bytes(), &result); err != nil || code != 0 || result.OK {
		t.Fatal("check lost known absence", code, err, diagnostic.String(), out.String())
	}
	if !strings.Contains(out.String(), "Secret value is absent.") || !strings.Contains(out.String(), "oberth secret put") {
		t.Fatal("check lost missing-value repair", out.String())
	}
}

func (f *composedFixture) failScheduledMissingSecret(t *testing.T, commit string) {
	t.Helper()
	child := f.fireScheduledChild(t, f.scheduledParent(t, commit), "2153")
	run := f.waitRun(t, func(r stateport.Run) bool { return r.ID == child.Name && r.Origin.WorkflowUID != "" })
	source := f.deliverLocated(t, run, sourcecontract.ScheduledLocator, nil)
	env, _ := f.composedSecretEnvironment(t, run)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	template := run.Admission.Workflow.Spec.Templates[0]
	command := f.composedSecretCommand(t, ctx, slices.Concat(template.Container.Command, template.Container.Args), env)
	command.Dir = source
	command.Env = []string{"HOME=", "XDG_CONFIG_HOME="}
	for key, value := range env {
		command.Env = append(command.Env, key+"="+value)
	}
	output, err := command.CombinedOutput()
	if err == nil || !strings.Contains(string(output), "No value is stored for this path.") || !strings.Contains(string(output), "registry/key") || !strings.Contains(string(output), "oberth secret put") {
		t.Fatal("missing scheduled secret lost its step failure and repair", err, string(output))
	}
	f.clock.Advance(f.deps.clock.Now().Sub(f.clock.Now()))
	f.endNative(t, run, 1)
	f.waitRun(t, func(r stateport.Run) bool { return r.ID == run.ID && r.Status == stepmodel.RunFailed })
	f.assertSecretScheduleActive(t, commit)
}
