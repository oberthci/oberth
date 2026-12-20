//go:build linux

package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestComposedSourcePinChangesWithoutDrainingRuns(t *testing.T) {
	f := composeFixtureFromCopy(t, composeBinary(t))
	seed := f.prepareCommit(t)
	descriptor := fmt.Sprintf(`{"version":1,"kind":"pin","repository":%q,"commit":%q}`, gittest.Repository, seed)
	document := strings.ReplaceAll(composedWorkflow, "/work/src", "/work/sources/lib")
	document = strings.Replace(document, `{"version":1,"kind":"main"}`, descriptor, 1)
	f.git.Write(t, ".oberth/build.yaml", []byte(document))
	f.git.CommitFile(t, "pinned source")
	f.prepareAdministrator(t)
	cancel, done := f.run(t)
	defer cancel()
	f.checkStarting(t, done)
	f.waitStarted(t, done)
	f.bindClient(t)
	pushed, err := f.pushResult(t, "refs/heads/pinned", "-o", "oberth.run=1")
	if err == nil || !strings.Contains(pushed, "source producer is not allowed") {
		t.Fatal("unapproved pin admitted", pushed, err)
	}
	command := sourcePinRemedy(t, pushed)
	cli, _, diagnostic := f.revokeApplication(t)
	if code := cli.run(t.Context(), remedyWords(t, command)[1:]); code != 0 {
		t.Fatal("source remedy failed", code, diagnostic.String())
	}
	if pushed, err = f.pushResult(t, "refs/heads/pinned", "-o", "oberth.run=1"); err != nil {
		t.Fatal("allowed pin refused", pushed, err)
	}
	run := f.waitRun(t, func(r stateport.Run) bool { return r.Origin.WorkflowUID != "" })
	if len(run.Admission.SourceBindings) != 1 || run.Admission.SourceBindings[0].Revision.Commit != seed {
		t.Fatal("pin changed commit", run.Admission.SourceBindings)
	}
	if idle, err := f.owners.c.store.Idle(t.Context()); err != nil || idle {
		t.Fatal("fixture has no run in flight", err)
	}
	f.changeSourcePinWithRunInFlight(t)
	f.assertLiveSourcePinStatus(t)
	audits, err := f.owners.c.store.AdministrativeAudit(t.Context(), nil, stateport.AdministrativeFilter{Action: "authority.changed", Limit: 20})
	if err != nil || len(audits) != 3 {
		t.Fatal("live policy changes were not audited", audits, err)
	}
	select {
	case err := <-done:
		t.Fatal("server stopped during policy changes", err)
	default:
	}
}

func sourcePinRemedy(t *testing.T, pushed string) string {
	t.Helper()
	var command string
	for _, line := range strings.Split(pushed, "\n") {
		if start := strings.Index(line, "oberth access allow "); start >= 0 {
			command = strings.TrimSpace(line[start:])
		}
	}
	if command == "" {
		t.Fatal("source refusal has no live remedy", pushed)
	}
	return command
}

func (f *composedFixture) changeSourcePinWithRunInFlight(t *testing.T) {
	t.Helper()
	cli, out, diagnostic := f.revokeApplication(t)
	out.Reset()
	diagnostic.Reset()
	if code := cli.run(t.Context(), []string{"access", "revoke", gittest.Repository, "--kind", "source-pin", "--producer", gittest.Repository}); code != 0 {
		t.Fatal("live revoke failed", code, diagnostic.String())
	}
	if pushed, err := f.pushResult(t, "refs/heads/revoked-pin", "-o", "oberth.run=1"); err == nil || !strings.Contains(pushed, "source producer is not allowed") {
		t.Fatal("revoked pin admitted", pushed, err)
	}
	if idle, err := f.owners.c.store.Idle(t.Context()); err != nil || idle {
		t.Fatal("policy change drained run", err)
	}
	out.Reset()
	diagnostic.Reset()
	if code := cli.run(t.Context(), []string{"access", "allow", "--kind", "source-pin", gittest.Repository, gittest.Repository}); code != 0 {
		t.Fatal("allow with active run failed", code, diagnostic.String())
	}
}

func (f *composedFixture) assertLiveSourcePinStatus(t *testing.T) {
	t.Helper()
	var status apicontract.SystemStatus
	if err := f.administratorClient(t).Invoke(t.Context(), "system_status", apicontract.SystemStatusArgs{}, &status); err != nil {
		t.Fatal("original administrator stopped working", err)
	}
	found := false
	if status.Settings != nil {
		for _, setting := range *status.Settings {
			if setting.Name == apicontract.SettingSourcePins && setting.Value == "1" {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("status lost live pin count", status.Settings)
	}
}
