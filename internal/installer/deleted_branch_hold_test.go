package installer_test

import (
	"context"
	"errors"
	"github.com/oberthci/oberth/internal/installer"
	"github.com/oberthci/oberth/internal/model"
	"strings"
	"testing"
)

func TestRVUnknownWantedHoldKeepsOberthAdvice(t *testing.T) {
	f, m := maintenanceFixture(t)
	m.LiveHolds = func(context.Context) (installer.HoldSummary, error) {
		s := installer.HoldSummary{Profile: "wanted-installation"}
		s.Add(model.LiveHold{HeldNotice: model.HeldNotice{RunID: "wanted-running-run", Step: "build", PodUID: "held-uid"}, PodName: "held-pod", AvailabilityUnknown: true})
		return s, nil
	}
	_, err := m.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{})
	var p *installer.Problem
	if !errors.As(err, &p) {
		t.Fatal(err)
	}
	if !strings.Contains(p.Detail, "oberth") || !strings.Contains(p.Detail, "wanted-installation") || strings.Contains(p.Detail, "kubectl") {
		t.Fatalf("wanted hold gets destructive unprofiled remedy: %s", p.Detail)
	}
}
