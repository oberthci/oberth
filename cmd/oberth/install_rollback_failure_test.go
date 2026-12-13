package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/installer"
)

func TestRollbackFailurePrintsStepObjectCauseAndChanges(t *testing.T) {
	for _, cause := range []error{errors.New("native mutation refused"), context.Canceled} {
		var diagnostic bytes.Buffer
		app := application{diagnostic: &diagnostic}
		detail := "Step: release Workflow finalizer\nObject: Workflow jobs/worker\nCause: native mutation refused\nChanges: 1 objects confirmed updated."
		err := installer.NewProblem("finalizers", cause, detail)
		code := app.failed(installationFailure(err))
		if code != 1 && !errors.Is(cause, context.Canceled) || code != 130 && errors.Is(cause, context.Canceled) {
			t.Fatal("failure exit code changed", code)
		}
		for _, text := range []string{"Step:", "Workflow jobs/worker", "Cause:", "Changes:"} {
			if !strings.Contains(diagnostic.String(), text) {
				t.Fatal("rollback stopped without useful diagnostics", text, diagnostic.String())
			}
		}
		if strings.Contains(diagnostic.String(), "Command failed.") {
			t.Fatal("rollback collapsed to generic failure", diagnostic.String())
		}
	}
}

func TestRollbackCommandUsesUpgradeLiveHoldRefusalBeforeWrites(t *testing.T) {
	f := signedMaintenanceFixture(t)
	upgradeSignedFixture(t, &f)
	bindings := upgradeHoldBindings()
	remoteApp, _, _ := installationTestRemote(t, bindings)
	// The in-memory API fixture authenticates a synthetic bearer; it has no
	// TLS transport to authenticate the profile certificate used by the command.
	transport := remoteApp.config.Transport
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
	app, out, diagnostic := f.rollbackApplication(t)
	applies := len(f.charts.Applies)
	code := app.run(t.Context(), []string{"rollback", "--release-dir", f.previous, "--yes"})
	if code != 1 || len(f.charts.Applies) != applies || out.Len() != 0 {
		t.Fatal("rollback with holds changed chart", code, out, diagnostic)
	}
	for _, text := range []string{"holds are live", "release or wait for holds to expire", "Step: check live holds", "Changes: none"} {
		if !strings.Contains(diagnostic.String(), text) {
			t.Fatal("rollback skipped shared upgrade hold rule", text, diagnostic)
		}
	}
}

func TestRollbackClientSetupStopNamesCauseWithoutWrites(t *testing.T) {
	f := signedMaintenanceFixture(t)
	f.session.profile.ServerURL = "://invalid"
	app, _, diagnostic := f.rollbackApplication(t)
	applies := len(f.charts.Applies)
	code := app.run(t.Context(), []string{"rollback", "--yes"})
	if code != 1 || len(f.charts.Applies) != applies {
		t.Fatal("client setup failure changed chart", code)
	}
	for _, text := range []string{"Step: connect rollback client", "Object: installation profile installed", "Cause:", "Changes: none"} {
		if !strings.Contains(diagnostic.String(), text) {
			t.Fatal("setup failure lost context", text, diagnostic)
		}
	}
}
