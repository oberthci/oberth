package installer_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/installer"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/secretstore"
	storefake "github.com/oberthci/oberth/internal/secretstore/fake"
)

func TestCurrentWriterPolicyUpgradeAndCompletionIssueNoRoot(t *testing.T) {
	t.Parallel()
	for _, source := range []string{"v0.30.22", "v0.30.23"} {
		t.Run(source, func(t *testing.T) {
			f, backend, m, _ := writerUpgradeFixture(t)
			f.charts.History.Deployed.Version = source
			f.charts.History.Latest = f.charts.History.Deployed
			target := loadFixture(t, releaseFor(t, "v0.30.24", 1))
			before := len(backend.Calls)
			runCurrentWriterUpgrade(t, f, m, target)
			pendingWriterCompletion(t, f)
			applies := len(f.charts.Applies)
			runCurrentWriterUpgrade(t, f, m, target)
			if len(f.charts.Applies) != applies {
				t.Fatal("current completion reapplied the chart")
			}
			assertNoRootGeneration(t, backend.Calls[before:])
		})
	}
}

func runCurrentWriterUpgrade(t *testing.T, f fixture, m installer.Maintenance, target installer.Release) {
	t.Helper()
	p, err := m.PlanUpgrade(t.Context(), target, f.choices, installer.UpgradeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Plan.Close()
	if strings.Contains(strings.Join(p.Plan.Review(), "\n"), "Store writer policy:") {
		t.Fatal("current source review advertised a policy transition")
	}
	if _, err = m.Upgrade(t.Context(), p, p.Plan.Digest(), nil); err != nil {
		t.Fatal(err)
	}
}

func pendingWriterCompletion(t *testing.T, f fixture) {
	t.Helper()
	r := readUpgradeRecord(t, f)
	r.State = "pending"
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(f.dir, "rollback.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
}

func assertNoRootGeneration(t *testing.T, calls []storefake.Call) {
	t.Helper()
	for _, call := range calls {
		if strings.HasPrefix(call.Path, "/sys/generate-root/") {
			t.Fatal("current install contacted root generation", call)
		}
	}
}

func TestWriterPolicyReviewRefusesPendingAuthorizationBeforeApply(t *testing.T) {
	t.Parallel()
	for _, complete := range []bool{false, true} {
		for _, pending := range []string{"writer-policy-setup.json", "recovery.backup-setup.json", "in-progress", "disabled"} {
			t.Run(boolText(complete)+"/"+pending, func(t *testing.T) {
				writerPendingReviewCase(t, complete, pending)
			})
		}
	}
}

func writerPendingReviewCase(t *testing.T, complete bool, pending string) {
	t.Helper()
	f, backend, m, target := writerUpgradeFixture(t)
	if complete {
		if err := runWriterPolicyUpgrade(t, f, m, target); err != nil {
			t.Fatal(err)
		}
		pendingWriterCompletion(t, f)
	}
	setWriterPendingAuthorization(t, f, backend, pending)
	before, applies := len(backend.Calls), len(f.charts.Applies)
	p, err := m.PlanUpgrade(t.Context(), target, f.choices, installer.UpgradeOptions{})
	if p != nil {
		p.Plan.Close()
	}
	assertWriterPendingRefusal(t, err, pending)
	if len(f.charts.Applies) != applies {
		t.Fatal("refused review applied the chart")
	}
	for _, call := range backend.Calls[before:] {
		if call.Method != "GET" {
			t.Fatal("refused review changed the store", call)
		}
	}
}

func setWriterPendingAuthorization(t *testing.T, f fixture, backend *storefake.Store, pending string) {
	t.Helper()
	if strings.HasSuffix(pending, ".json") {
		if err := os.WriteFile(filepath.Join(f.dir, pending), []byte("public-receipt"), 0600); err != nil {
			t.Fatal(err)
		}
	} else {
		f.engine.OpenStore = func(context.Context, secretstore.Config) (*secretstore.Client, func(), error) {
			c, err := secretstore.New(secretstore.Connection{URL: "https://store.oberth.svc", Transport: writerGenerationStatus{backend, pending}})
			return c, func() {}, err
		}
	}
	// Review must not need the share, even for an interrupted ready target.
	if err := os.Remove(filepath.Join(f.dir, "recovery")); err != nil {
		t.Fatal(err)
	}
}

func assertWriterPendingRefusal(t *testing.T, err error, pending string) {
	t.Helper()
	want := "Store root authorization needs cleanup."
	switch pending {
	case "in-progress":
		want = "Store root generation is unfinished."
	case "disabled":
		want = "Store root generation is disabled."
	}
	refusal := publicerr.Classify(err)
	if err == nil || refusal.Reason() != want || len(refusal.Reason()) > 40 || len(refusal.Remedy()) > 120 {
		t.Fatal("review did not refuse pending authorization before chart apply", err)
	}
	if pending == "in-progress" && refusal.Remedy() != "Cancel it with DELETE sys/generate-root/attempt, check the saved share, then retry the operation." {
		t.Fatal("unfinished upgrade review remedy differs", refusal.Remedy())
	}
	if pending != "disabled" && !strings.Contains(refusal.Detail, "retry upgrade") {
		t.Fatal("pending upgrade did not name retry upgrade", refusal.Detail)
	}
}

type writerGenerationStatus struct {
	backend *storefake.Store
	status  string
}

func (s writerGenerationStatus) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Path == "/v1/sys/generate-root/attempt" {
		code, body := 200, `{"started":true,"nonce":"other-attempt","complete":false}`
		if s.status == "disabled" {
			code, body = 405, `{}`
		}
		response := storeHTTP(r, code)
		response.Body = io.NopCloser(strings.NewReader(body))
		return response, nil
	}
	return s.backend.RoundTrip(r)
}
