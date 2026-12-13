package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
)

func TestMaintenanceHoldRefusalNamesRunsForUpgradeAndRollback(t *testing.T) {
	details := map[int]string{}
	for _, command := range []string{"upgrade", "rollback"} {
		for _, count := range []int{0, 1, 5, 6} {
			t.Run(fmt.Sprintf("%s/%d", command, count), func(t *testing.T) {
				body := maintenanceHoldTextCase(t, command, count)
				if command == "upgrade" {
					details[count] = body
				} else if body != details[count] {
					t.Fatal("commands disagree on hold refusal text", body, details[count])
				}
			})
		}
	}
}

func maintenanceHoldTextCase(t *testing.T, command string, count int) string {
	t.Helper()
	code, diagnostic := runHeldMaintenance(t, command, maintenanceTextBindings(count))
	if count == 0 {
		if code != 0 {
			t.Fatal("no holds refused maintenance", code, diagnostic)
		}
		return ""
	}
	if code != 1 {
		t.Fatal("live holds did not refuse maintenance", code, diagnostic)
	}
	return assertMaintenanceHoldRows(t, diagnostic, count)
}

// runHeldMaintenance runs the whole command while one Workflow is active.
func runHeldMaintenance(t *testing.T, command string, bindings apicontract.Bindings) (int, string) {
	t.Helper()
	f := signedMaintenanceFixture(t)
	if command == "rollback" {
		upgradeSignedFixture(t, &f)
	}
	remoteApp, _, _ := installationTestRemote(t, bindings)
	transport := remoteApp.config.Transport
	// The in-memory API uses synthetic bearer auth instead of the profile's TLS.
	remoteApp.config.Transport = testTransport(func(r *http.Request) (*http.Response, error) {
		r = r.Clone(r.Context())
		r.Header.Set("Authorization", "Bearer valid")
		return transport.RoundTrip(r)
	})
	f.session.app.config = remoteApp.config
	f.session.engine.Cluster.Config.WrapTransport = func(http.RoundTripper) http.RoundTripper {
		return testTransport(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"apiVersion":"argoproj.io/v1alpha1","kind":"WorkflowList","items":[{"metadata":{"name":"active"},"status":{"phase":"Running"}}]}`))}, nil
		})
	}
	app, _, diagnostic := f.rollbackApplication(t)
	args := []string{"rollback", "--release-dir", f.previous, "--yes"}
	if command == "upgrade" {
		args = []string{"upgrade", "--version", "v0.30.25", "--release-dir", f.target, "--no-backup", "--dry-run"}
	}
	return app.run(t.Context(), args), diagnostic.String()
}

func assertMaintenanceHoldRows(t *testing.T, text string, count int) string {
	t.Helper()
	if got := strings.Count(text, "oberth run hold release "); got != min(count, 5) {
		t.Fatal("hold detail cap or release commands missing", got, text)
	}
	for i := 1; i <= min(count, 5); i++ {
		id := fmt.Sprintf("%08x%024x", i, 0)
		for _, word := range []string{id[:8], maintenanceTextStep(i), "2m5s"} {
			if !strings.Contains(text, word) {
				t.Fatal("hold detail truncated", word, text)
			}
		}
		assertMaintenanceReleaseCommand(t, text, id, maintenanceTextStep(i))
	}
	if (count == 6) != strings.Contains(text, "and 1 more") {
		t.Fatal("hold omission count wrong", text)
	}
	_, body, found := strings.Cut(text, fmt.Sprintf("%d holds are live; release or wait for holds to expire.", count))
	if !found {
		t.Fatal("shared refusal header lost", text)
	}
	return body
}

func maintenanceTextStep(i int) string {
	return fmt.Sprintf("compile-%d-", i) + strings.Repeat("x", 52)
}

func maintenanceTextBindings(count int) apicontract.Bindings {
	bindings := fake.Bindings()
	bindings.AdminVersion.Handler = &fake.Handler[apicontract.AdminVersionArgs, apicontract.SystemStatus]{Value: apicontract.SystemStatus{Version: "v0.30.24", SchemaVersion: store.Schema, Protocol: stateport.DefaultProtocol(), Ready: true}}
	var runs []apicontract.RunRecord
	for i := 1; i <= count; i++ {
		runs = append(runs, apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: fmt.Sprintf("%08x%024x", i, 0)}})
	}
	bindings.RunList.Handler = &fake.Handler[apicontract.RunListArgs, apicontract.RunPage]{Value: apicontract.RunPage{Runs: runs}}
	call := 0
	bindings.RunHoldList.Handler = &fake.Handler[apicontract.RunHoldListArgs, apicontract.HoldPage]{Run: func(context.Context) (apicontract.HoldPage, error) {
		call++
		i := (call-1)%max(count, 1) + 1
		return apicontract.HoldPage{Holds: []model.LiveHold{{HeldNotice: model.HeldNotice{Step: maintenanceTextStep(i), PodUID: "held"}, RemainingMS: 125000}}}, nil
	}}
	return bindings
}

func assertMaintenanceReleaseCommand(t *testing.T, text, id, step string) {
	t.Helper()
	for _, line := range strings.Split(text, "\n") {
		if !strings.Contains(line, "oberth run hold release ") || !strings.Contains(line, id) {
			continue
		}
		want := apicontract.RunHoldAbandonArgs{ID: id, Step: step, Category: "infra", Reason: "installation maintenance"}
		assertMaintenanceReleaseCommandLine(t, line, want)
		return
	}
	t.Fatal("missing whole release command", id, text)
}

func assertMaintenanceReleaseCommandLine(t *testing.T, line string, want apicontract.RunHoldAbandonArgs) {
	t.Helper()
	words, ok := shellWords(line)
	if ok && strings.HasPrefix(words[0], "OBERTH_PROFILE=") {
		words = words[1:]
	}
	if ok && words[0] == "oberth" {
		words = words[1:]
	}
	if !ok {
		t.Fatal("release command is not copyable", line)
	}
	row, tail, ok := findCommand(commands(), words)
	if !ok {
		t.Fatal("release command missing", line)
	}
	raw, problems := row.toolArgs(t.Context(), tail, strings.NewReader(""), nil)
	var args apicontract.RunHoldAbandonArgs
	if err := json.Unmarshal(raw, &args); err != nil || len(problems) != 0 || args != want {
		t.Fatal("release command cannot end this hold", line, string(raw), problems, err)
	}
}

func TestMaintenanceReleaseCommandPreservesAuthoredStep(t *testing.T) {
	id := strings.Repeat("a", 32)
	for _, step := range []string{"stage with 'quotes'", "-stage", strings.Repeat("x", 120)} {
		assertMaintenanceReleaseCommand(t, publicerr.HoldReleaseCommand(id, step, ""), id, step)
	}
}
