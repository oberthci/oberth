package installer_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/installer"
	appsv1 "k8s.io/api/apps/v1"
)

func chartServerDeployment(t *testing.T) appsv1.Deployment {
	t.Helper()
	var d appsv1.Deployment
	if err := json.Unmarshal([]byte(jsonOf(t, object(t, rendered(t, nil), "Deployment", "oberth"))), &d); err != nil {
		t.Fatal(err)
	}
	// The API server defaults an omitted Deployment progress deadline to 600 seconds.
	if d.Spec.ProgressDeadlineSeconds == nil {
		d.Spec.ProgressDeadlineSeconds = new(int32(600))
	}
	return d
}

func TestChartProgressDeadlineCoversStartupAllowance(t *testing.T) {
	d := chartServerDeployment(t)
	probe := d.Spec.Template.Spec.Containers[0].StartupProbe
	allowance := time.Duration(probe.PeriodSeconds*probe.FailureThreshold) * time.Second
	deadline := time.Duration(*d.Spec.ProgressDeadlineSeconds) * time.Second
	if allowance != installer.ReadinessTimeout || deadline < allowance+time.Minute {
		t.Fatalf("progress deadline %v must cover startup allowance %v plus one minute; readiness timeout %v", deadline, allowance, installer.ReadinessTimeout)
	}
}

func TestUpgradeSlowMigrationWithinChartStartupAllowance(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := chartServerDeployment(t)
		f, m := rolloutMaintenanceFixture(t)
		serverRolloutFixture(t, f, *d.Spec.ProgressDeadlineSeconds)
		p, err := m.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{NoBackup: true})
		if err != nil {
			t.Fatal(err)
		}
		defer p.Plan.Close()
		started := f.engine.Now()
		f.engine.Pause = func(ctx context.Context) error {
			timer := time.NewTimer(30 * time.Second)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-timer.C:
				return nil
			}
		}
		f.engine.CheckEndpoint = func(context.Context, installer.Profile) error {
			if f.engine.Now().Sub(started) < 11*time.Minute {
				return installer.NewProblem("starting", nil, "migration in progress")
			}
			return nil
		}
		progress := 0
		_, err = m.Upgrade(t.Context(), p, p.Plan.Digest(), func(phase installer.Phase) error {
			if strings.HasPrefix(string(phase), string(installer.Waiting)) {
				progress++
			}
			return nil
		})
		if err != nil || f.engine.Now().Sub(started) != 11*time.Minute || progress == 0 || readUpgradeRecord(t, f).State != "completed" {
			t.Fatalf("slow migration lost rollout progress: elapsed=%v progress=%d error=%v", f.engine.Now().Sub(started), progress, err)
		}
	})
}
