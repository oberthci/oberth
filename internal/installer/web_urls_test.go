package installer_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/installer"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestWebURLsSurviveSignedUpgrade(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.choices.URL = "https://direct.example:30443"
	f.choices.WebURLs = []string{"https://web.example", "https://other.example:9443"}
	apply(t, f, prepare(t, f))
	f.charts.History.Deployed.Version = "v0.30.24"
	f.charts.History.Latest = f.charts.History.Deployed
	setInstalledMetadata(t, f, "local", 1)
	f.release = loadFixture(t, releaseFixture(t))
	_, options := backupFixture(t)
	m := installer.Maintenance{Engine: f.engine, Options: options, ActiveRuns: func(context.Context, string) (int, error) { return 0, nil }}
	p, err := m.PlanUpgrade(t.Context(), f.release, installer.Choices{Context: "test"}, installer.UpgradeOptions{NoBackup: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Plan.Close()
	if _, err = m.Upgrade(t.Context(), p, p.Plan.Digest(), nil); err != nil {
		t.Fatal(err)
	}
	last := f.charts.Applies[len(f.charts.Applies)-1]
	cm := object(t, rendered(t, last.Values), "ConfigMap", "oberth-server")["data"].(map[string]any)
	var config struct {
		Public struct {
			URL     string   `json:"url"`
			WebURLs []string `json:"web_urls"`
		} `json:"public"`
	}
	if err := json.Unmarshal([]byte(cm["server.json"].(string)), &config); err != nil {
		t.Fatal(err)
	}
	if config.Public.URL != f.choices.URL || !reflect.DeepEqual(config.Public.WebURLs, f.choices.WebURLs) {
		t.Fatal("upgrade lost browser origins or changed direct URL", config.Public)
	}
	for _, address := range f.choices.WebURLs {
		if !slices.Contains(p.Plan.Review(), "Additional browser origin: "+address) {
			t.Fatal("upgrade review lost a saved browser origin", p.Plan.Review())
		}
	}
}

func TestReviewShowsWholeWebOrigins(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.choices.WebURLs = []string{"https://" + strings.Repeat("browser.", 10) + "example:9443", "https://xn--bcher-kva.example"}
	p := prepare(t, f)
	for _, address := range f.choices.WebURLs {
		if !slices.Contains(p.Review(), "Additional browser origin: "+address) || !strings.Contains(strings.Join(p.Detail(), "\n"), address) {
			t.Fatal("review hid or split browser origin", address, p.Review())
		}
	}
}

func TestWebURLsReplaceAndClearSavedList(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.choices.WebURLs = []string{"https://old.example"}
	apply(t, f, prepare(t, f))
	for _, addresses := range [][]string{{"https://replacement.example:9443"}, {}} {
		f.choices = installer.Choices{Context: "test", WebURLs: addresses}
		plan := prepare(t, f)
		if len(addresses) == 0 && !slices.Contains(plan.Review(), "Additional browser origins: none") {
			t.Fatal("review hid the cleared list", plan.Review())
		}
		apply(t, f, plan)
		public := f.charts.History.Deployed.Values["server"].(map[string]any)["public"].(map[string]any)
		if jsonOf(t, public["web_urls"]) != jsonOf(t, addresses) {
			t.Fatal("saved browser origins were not replaced", public)
		}
	}
}

func TestInstallRefusesInvalidWebOriginsWithBoundedRecovery(t *testing.T) {
	t.Parallel()
	for _, address := range []string{"http://web.example", "https://*.example", "https://user@web.example", "https://web.example/path", "https://web.example/", "https://web.example?", "https://web.example#", "https://web.example:0", "https://web.example:65536", "https://web.example:", "https://bücher.example"} {
		f := setup(t)
		f.choices.WebURLs = []string{address}
		p, err := f.engine.Prepare(t.Context(), f.release, f.choices)
		var problem *installer.Problem
		if p != nil || !errors.As(err, &problem) || !strings.HasPrefix(problem.Code, "web-url") || len(f.charts.Previews) != 0 {
			t.Fatal("invalid browser origin reached review", address, err)
		}
		for _, bound := range []int{40, 80} {
			if err := publicerr.CheckMessage(problem.Reason, bound); err != nil {
				t.Fatal(bound, err)
			}
		}
		if err := publicerr.CheckMessage(problem.Remedy, 120); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(address, "bücher") {
			if problem.Detail != "--web-url https://xn--bcher-kva.example" {
				t.Fatal("browser host lacks punycode recovery", problem)
			}
			f.choices.WebURLs = []string{strings.TrimPrefix(problem.Detail, "--web-url ")}
			prepare(t, f)
		}
	}
}

func TestReadyUpgradeDoesNotDropWebURLChanges(t *testing.T) {
	t.Parallel()
	f, m, target := pendingWithOlderBackups(t)
	f.engine.CheckEndpoint = func(context.Context, installer.Profile) error { return nil }
	choices := installer.Choices{Context: f.choices.Context, WebURLs: []string{"https://web.example"}}
	_, err := m.PlanUpgrade(t.Context(), target, choices, installer.UpgradeOptions{})
	var problem *installer.Problem
	if !errors.As(err, &problem) || problem.Code != "web-url-completion" {
		t.Fatal("completion would drop the reviewed browser origin", err)
	}
	if err := publicerr.CheckMessage(problem.Reason, 40); err != nil {
		t.Fatal(err)
	}
	if err := publicerr.CheckMessage(problem.Remedy, 120); err != nil {
		t.Fatal(err)
	}
	complete, err := m.PlanUpgrade(t.Context(), target, f.choices, installer.UpgradeOptions{})
	if err != nil {
		t.Fatal("unchanged completion refused", err)
	}
	complete.Plan.Close()
}
