package installer_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/installer"
	"github.com/oberthci/oberth/internal/model"
)

func TestMaintenanceReviewsAndDocsShareOutageNotice(t *testing.T) {
	f, m := maintenanceFixture(t)
	p, err := m.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Plan.Close()
	want := []string{"Server away: about a minute; running and queued work continues. The workflow controller may restart.", "New pushes, log follow and commands may wait or fail during that time."}
	t.Run("upgrade", func(t *testing.T) { assertMaintenanceReviewNotice(t, p.Plan.Review(), want) })
	assertMaintenanceReviewJSON(t, p.Plan)
	if _, err = m.Upgrade(t.Context(), p, p.Plan.Digest(), nil); err != nil {
		t.Fatal(err)
	}
	rollback, err := m.RollbackReview()
	if err != nil {
		t.Fatal(err)
	}
	t.Run("rollback", func(t *testing.T) { assertMaintenanceReviewNotice(t, rollback, want) })
	docs, err := os.ReadFile("../../docs/install.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range want {
		if !strings.Contains(string(docs), line) {
			t.Fatal("upgrade docs differ from review", line)
		}
	}
}

func assertMaintenanceReviewJSON(t *testing.T, plan *installer.Plan) {
	t.Helper()
	raw, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	var encoded map[string]json.RawMessage
	if err = json.Unmarshal(raw, &encoded); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"version", "context", "cluster_uid", "review", "images", "approval_digest"} {
		if encoded[key] == nil {
			t.Fatal("review JSON key missing", key)
		}
	}
	if len(encoded) != 6 {
		t.Fatal("review JSON shape changed", string(raw))
	}
	var review []string
	if err = json.Unmarshal(encoded["review"], &review); err != nil || !reflect.DeepEqual(review, plan.Review()) {
		t.Fatal("JSON review lost full notice", err, string(raw))
	}
}

func assertMaintenanceReviewNotice(t *testing.T, lines, want []string) {
	t.Helper()
	for _, line := range want {
		found := false
		for _, got := range lines {
			found = found || got == line
		}
		if !found {
			t.Fatal("maintenance review is missing whole outage notice", line, lines)
		}
	}
	if strings.Contains(strings.Join(lines, "\n"), "finish before upgrade") {
		t.Fatal("review asks all running work to stop", lines)
	}
}

func TestMaintenanceHoldSummaryIsBoundedAndKeepsUnknownHolds(t *testing.T) {
	var summary installer.HoldSummary
	summary.Add(model.LiveHold{HeldNotice: model.HeldNotice{Step: "unarmed"}})
	for i := 0; i < 6; i++ {
		summary.Add(model.LiveHold{HeldNotice: model.HeldNotice{PodUID: "held"}, AvailabilityUnknown: true})
	}
	if summary.Count != 6 || len(summary.Holds) != 5 {
		t.Fatal("hold summary lost armed rows or became unbounded", summary)
	}
}

func TestCompletedRollbackReviewDoesNotAnnounceAnotherOutage(t *testing.T) {
	_, m := upgradedRollbackFixture(t)
	if err := m.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	lines, err := m.RollbackReview()
	if err != nil || strings.Contains(strings.Join(lines, "\n"), "Server away: about a minute") {
		t.Fatal("completed rollback promises another outage", lines, err)
	}
}

func TestMaintenanceHoldRefusalReportsUnknownAndPausedTime(t *testing.T) {
	f, m := maintenanceFixture(t)
	for _, clock := range []struct {
		unknown, paused bool
		want            string
	}{{true, false, "unknown"}, {false, true, "2m5s (paused)"}} {
		t.Run(clock.want, func(t *testing.T) {
			var holds installer.HoldSummary
			holds.Add(model.LiveHold{HeldNotice: model.HeldNotice{RunID: "11111111222222223333333344444444", Step: "compile", PodUID: "held"}, RemainingSeconds: 125, AvailabilityUnknown: clock.unknown, TTLPaused: clock.paused})
			m.LiveHolds = func(context.Context) (installer.HoldSummary, error) { return holds, nil }
			_, err := m.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{})
			var refusal *installer.Problem
			if !errors.As(err, &refusal) || !strings.Contains(refusal.Detail, fmt.Sprintf("time left %s.", clock.want)) {
				t.Fatal("hold clock invented an expiry", err)
			}
		})
	}
}

func TestUpgradeReviewExplainsContinuingRunsAndSecretGap(t *testing.T) {
	f, m := maintenanceFixture(t)
	p, err := m.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Plan.Close()
	text := strings.Join(p.Plan.Review(), "\n")
	for _, want := range []string{"Runs: 3; running and queued workflows continue.", "A secret step starting during the short server gap can fail.", "Unlabelled workflows stay outside Oberth."} {
		if !strings.Contains(text, want) {
			t.Fatal("missing upgrade fact", want, text)
		}
	}
	if strings.Contains(text, "finish those first") {
		t.Fatal(text)
	}
	assertMaintenanceReviewJSON(t, p.Plan)
}

func TestUpgradeReviewOnlyUninstallReleasesArchiveFinalizers(t *testing.T) {
	f, m := maintenanceFixture(t)
	p, err := m.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Plan.Close()
	text := strings.Join(p.Plan.Review(), "\n")
	if !strings.Contains(text, "Uninstall releases archive finalizers first; preserve needed logs before uninstall.") || strings.Contains(text, "Rollback and uninstall release archive finalizers") {
		t.Fatal(text)
	}
}
