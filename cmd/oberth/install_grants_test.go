package main

import (
	"net"
	"net/http"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/installer"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
)

func TestUpgradeCommandRefusesDelegatedGrantDowngrade(t *testing.T) {
	t.Parallel()
	for _, dry := range []bool{false, true} {
		t.Run(map[bool]string{false: "apply", true: "dry run"}[dry], func(t *testing.T) {
			f := signedMaintenanceFixture(t)
			f.charts.History.Deployed.Version = "v0.30.28"
			f.charts.History.Latest = f.charts.History.Deployed
			_, target := signedInstallRelease(t, "v0.30.27")
			bindings := fake.Bindings()
			bindings.AdminVersion.Handler = &fake.Handler[apicontract.AdminVersionArgs, apicontract.SystemStatus]{Value: apicontract.SystemStatus{SchemaVersion: store.Schema, Protocol: stateport.DefaultProtocol()}}
			grants := &fake.Handler[apicontract.AccessListArgs, apicontract.GrantPage]{Value: apicontract.GrantPage{Grants: []apicontract.Grant{{Repo: "origin/team/app", Path: "release-bot", Status: "approved"}}}}
			bindings.AccessList.Handler = grants
			server, _, _ := fixture(t, bindings)
			f.session.app.config = server.config
			f.session.app.config.Transport = testTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path == "/mcp" {
					t.Error("downgrade check depends on matching MCP versions")
				}
				r.Header.Set("Authorization", "Bearer valid")
				return server.config.Transport.RoundTrip(r)
			})
			app, _, diagnostic := f.rollbackApplication(t)
			history, applies := f.charts.History, len(f.charts.Applies)
			args := []string{"upgrade", "--version", "v0.30.27", "--release-dir", target, "--no-backup", "--yes"}
			if dry {
				args = append(args, "--dry-run")
			}
			if code := app.run(t.Context(), args); code != 1 || !strings.Contains(diagnostic.String(), "Target can't read delegated grants.") {
				t.Fatal("command accepted incompatible grants", code, diagnostic)
			}
			if !reflect.DeepEqual(history, f.charts.History) || applies != len(f.charts.Applies) {
				t.Fatal("refused command changed installation")
			}
			inputs, _, calls := grants.Observed()
			if calls != 2 || len(inputs) != 2 || inputs[0].Kind != "release-rerun" || inputs[1].Kind != "release-identity" {
				t.Fatal("downgrade omitted live grant read", inputs, calls)
			}
		})
	}
}

func TestRollbackCommandOfflineGrantOverridePrintsRecovery(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		f := signedMaintenanceFixture(t)
		release, _ := signedInstallRelease(t, "v0.30.28")
		m := installer.Maintenance{Engine: f.session.engine, Options: f.session.options}
		plan, err := m.PlanUpgrade(t.Context(), release, f.session.choices, installer.UpgradeOptions{NoBackup: true})
		if err != nil {
			t.Fatal(err)
		}
		defer plan.Plan.Close()
		if _, err := m.Upgrade(t.Context(), plan, plan.Plan.Digest(), nil); err != nil {
			t.Fatal(err)
		}
		f.session.app.config = client.Config{Now: f.session.engine.Now, Transport: testTransport(func(*http.Request) (*http.Response, error) {
			return nil, &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
		})}
		app, out, diagnostic := f.rollbackApplication(t)
		args := []string{"rollback", "--release-dir", f.previous, "--yes"}
		if code := app.run(t.Context(), args); code != 1 || !strings.Contains(diagnostic.String(), "Cannot check live delegated grants.") {
			t.Fatal("default failed open", code, diagnostic)
		}
		diagnostic.Reset()
		if code := app.run(t.Context(), append(args, "--force-downgrade-without-grant-check")); code != 0 {
			t.Fatal("offline override failed", code, diagnostic)
		}
		if !strings.Contains(out.String(), installer.GrantDowngradeRecovery) || !strings.Contains(out.String(), "Rolled back to v0.30.24") {
			t.Fatal("missing recovery or rollback result", out)
		}
	})
}
