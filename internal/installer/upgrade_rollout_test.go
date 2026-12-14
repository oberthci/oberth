package installer_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/installer"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/clock"
)

func rolloutMaintenanceFixture(t *testing.T) (fixture, installer.Maintenance) {
	t.Helper()
	f := setup(t)
	f.engine.Now = clock.RealClock{}.Now
	return maintenanceFromFixture(t, f)
}

func serverRolloutFixture(t *testing.T, f fixture, seconds int32) *appsv1.Deployment {
	t.Helper()
	d, err := f.client.AppsV1().Deployments("oberth").Get(t.Context(), "oberth", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	d.Generation = 2
	d.Spec.ProgressDeadlineSeconds = &seconds
	d.Status.ObservedGeneration = 2
	d.Status.Conditions = []appsv1.DeploymentCondition{{Type: appsv1.DeploymentProgressing, Status: corev1.ConditionTrue, Reason: "ReplicaSetUpdated", LastUpdateTime: metav1.NewTime(f.engine.Now())}}
	setRolloutState(t, f, d)
	return d
}

func TestUpgradePollsTransientTLSAndStatusUntilReady(t *testing.T) {
	t.Parallel()
	for _, code := range []string{"tls", "starting", "connect", "ready-version", "replica failure"} {
		t.Run(code, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				pollTransientUpgrade(t, code)
			})
		})
	}
}

func TestUpgradeUnreadyReportsRolloutCauseAndCanRecover(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"controller failure", "controller creation failure", "deadline", "stalled probe", "schema change"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				unreadyUpgrade(t, mode)
			})
		})
	}
}

func TestUpgradeUsesCurrentRolloutProgress(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"existing progress", "new progress", "stale failure", "completed rollout", "completed endpoint lag", "paused rollout", "paused resumes", "parent cancellation"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				currentRolloutProgress(t, mode)
			})
		})
	}
}

func pollTransientUpgrade(t *testing.T, code string) {
	f, m := rolloutMaintenanceFixture(t)
	code = transientUpgradeDeployment(t, f, code)
	p, err := m.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{NoBackup: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Plan.Close()
	timeline := clock.RealClock{}
	started := timeline.Now()
	checks := 0
	f.engine.CheckEndpoint = func(context.Context, installer.Profile) error {
		checks++
		if timeline.Since(started) < 30*time.Second {
			return installer.NewProblem(code, nil, "transient rollout response")
		}
		return nil
	}
	var waiting []string
	before := len(f.charts.Applies)
	result, err := m.Upgrade(t.Context(), p, p.Plan.Digest(), func(phase installer.Phase) error {
		if strings.HasPrefix(string(phase), string(installer.Waiting)) {
			waiting = append(waiting, string(phase))
		}
		return nil
	})
	if err != nil || result.Upgrade.To != f.release.Version() || timeline.Since(started) != 30*time.Second || checks < 2 || len(f.charts.Applies) != before+1 || readUpgradeRecord(t, f).State != "completed" {
		t.Fatal("transient response interrupted upgrade", err, timeline.Since(started), checks)
	}
	if len(waiting) != 1 || !strings.Contains(waiting[0], "rollout") {
		t.Fatal("missing rollout waiting message", waiting)
	}
}

func unreadyUpgrade(t *testing.T, mode string) {
	f, m := rolloutMaintenanceFixture(t)
	d := serverRolloutFixture(t, f, 40)
	target := f.release
	if mode == "schema change" {
		target = loadFixture(t, releaseFor(t, f.release.Version(), 2))
	}
	p, err := m.PlanUpgrade(t.Context(), target, f.choices, installer.UpgradeOptions{NoBackup: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Plan.Close()
	timeline := clock.RealClock{}
	started := timeline.Now()
	want, elapsed := rolloutFailureExpectation(mode)
	f.engine.CheckEndpoint = failingRolloutEndpoint(t, f, d, mode)

	_, err = m.Upgrade(t.Context(), p, p.Plan.Digest(), nil)
	if err == nil || !strings.Contains(err.Error(), want) || timeline.Since(started) != elapsed || readUpgradeRecord(t, f).State != "pending" {
		t.Fatal("lost rollout cause or bound", err, timeline.Since(started))
	}
	if elapsed == 40*time.Second && !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("deadline cause missing", err)
	}
	completeFailedRollout(t, f, m, target)

}

func currentRolloutProgress(t *testing.T, mode string) {
	f, m := rolloutMaintenanceFixture(t)
	if rolloutEndpointDelay(mode) > 0 {
		f.engine.Timeout = 90 * time.Second
	}
	d := serverRolloutFixture(t, f, 40)
	p, err := m.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{NoBackup: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Plan.Close()
	started := f.engine.Now()
	configureRolloutProgress(d, mode, started)
	setRolloutState(t, f, d)
	configureProgressEndpoint(t, f, d, mode)
	ctx := t.Context()
	cancel := func() {}
	if mode == "parent cancellation" {
		ctx, cancel = context.WithTimeout(ctx, rolloutProgressDuration(mode))
	}
	defer cancel()
	_, err = m.Upgrade(ctx, p, p.Plan.Digest(), nil)
	assertRolloutProgressResult(t, mode, started, err)
}

func failingRolloutEndpoint(t *testing.T, f fixture, d *appsv1.Deployment, mode string) func(context.Context, installer.Profile) error {
	started := d.Status.Conditions[0].LastUpdateTime.Time
	t.Helper()
	return func(ctx context.Context, _ installer.Profile) error {
		if mode == "stalled probe" {
			<-ctx.Done()
		}
		cause, elapsed := rolloutFailureExpectation(mode)
		if elapsed < 40*time.Second && f.engine.Now().Sub(started) >= 20*time.Second {
			d.Status.Conditions[0].Status = corev1.ConditionFalse
			d.Status.Conditions[0].Reason = cause
			d.Status.Conditions[0].Message = "new replica never became available"
			if _, err := f.client.AppsV1().Deployments("oberth").UpdateStatus(ctx, d, metav1.UpdateOptions{}); err != nil {
				t.Fatal(err)
			}
		}
		return installer.NewProblem("tls", ctx.Err(), "transient TLS response")
	}
}
func completeFailedRollout(t *testing.T, f fixture, m installer.Maintenance, target installer.Release) {
	t.Helper()
	f.engine.CheckEndpoint = func(context.Context, installer.Profile) error { return nil }
	before := len(f.charts.Applies)
	recovery, err := m.PlanUpgrade(t.Context(), target, f.choices, installer.UpgradeOptions{NoBackup: true})
	if err != nil {
		t.Fatal(err)
	}
	defer recovery.Plan.Close()
	result, err := m.Upgrade(t.Context(), recovery, recovery.Plan.Digest(), nil)
	if err != nil || !strings.Contains(result.Next, "Upgrade completed") || len(f.charts.Applies) != before || readUpgradeRecord(t, f).State != "completed" {
		t.Fatal("interrupted upgrade no longer completes", result.Next, err)
	}
}

func configureRolloutProgress(d *appsv1.Deployment, mode string, started time.Time) {
	switch mode {
	case "existing progress":
		d.Status.Conditions[0].LastUpdateTime = metav1.NewTime(started.Add(-5100 * time.Millisecond))
	case "stale failure":
		d.Status.ObservedGeneration = 1
		d.Status.Conditions[0].Status = corev1.ConditionFalse
		d.Status.Conditions[0].Reason = "ProgressDeadlineExceeded"
	case "completed rollout", "completed endpoint lag":
		d.Status.Conditions[0].Reason = "NewReplicaSetAvailable"
		d.Status.Conditions[0].LastUpdateTime = metav1.NewTime(started.Add(-time.Hour))
	case "paused rollout", "paused resumes":
		d.Spec.Paused = true
		d.Status.Conditions[0].Status = corev1.ConditionUnknown
		d.Status.Conditions[0].Reason = "DeploymentPaused"
		d.Status.Conditions[0].LastUpdateTime = metav1.NewTime(started.Add(-time.Hour))
	}
}

func configureProgressEndpoint(t *testing.T, f fixture, d *appsv1.Deployment, mode string) {
	if rolloutEndpointDelay(mode) > 0 {
		f.engine.CheckEndpoint = delayedRolloutEndpoint(t, f, d, mode)
		return
	}
	started := f.engine.Now()
	t.Helper()
	progressed := false
	f.engine.CheckEndpoint = func(ctx context.Context, _ installer.Profile) error {
		if mode == "completed rollout" {
			return nil
		}
		if mode == "new progress" && !progressed && f.engine.Now().Sub(started) >= 20*time.Second {
			progressed = true
			d.Status.Conditions[0].LastUpdateTime = metav1.NewTime(f.engine.Now())
			if _, err := f.client.AppsV1().Deployments("oberth").UpdateStatus(ctx, d, metav1.UpdateOptions{}); err != nil {
				t.Fatal(err)
			}
		}
		return installer.NewProblem("tls", nil, "")
	}
}

func transientUpgradeDeployment(t *testing.T, f fixture, code string) string {
	t.Helper()
	d := serverRolloutFixture(t, f, 60)
	if code == "replica failure" {
		d.Status.Conditions = append(d.Status.Conditions, appsv1.DeploymentCondition{Type: appsv1.DeploymentReplicaFailure, Status: corev1.ConditionTrue, Reason: "FailedCreate", Message: "temporary quota shortage"})
		if _, err := f.client.AppsV1().Deployments("oberth").UpdateStatus(t.Context(), d, metav1.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
		return "tls"
	}
	return code
}

func rolloutFailureExpectation(mode string) (string, time.Duration) {
	switch mode {
	case "controller failure":
		return "ProgressDeadlineExceeded", 20250 * time.Millisecond
	case "controller creation failure":
		return "ReplicaSetCreateError", 20250 * time.Millisecond
	default:
		return "progress deadline", 40 * time.Second
	}
}

func TestUpgradeIgnoresReplicaFailureWhileProgressing(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) { readyRolloutUpgrade(t, "replica failure") })
}

func TestUpgradeKeepsReadyPausedDeployment(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) { readyRolloutUpgrade(t, "paused rollout") })
}

func readyRolloutUpgrade(t *testing.T, mode string) {
	t.Helper()
	f, m := rolloutMaintenanceFixture(t)
	if mode == "replica failure" {
		transientUpgradeDeployment(t, f, mode)
	} else {
		d := serverRolloutFixture(t, f, 40)
		configureRolloutProgress(d, mode, f.engine.Now())
		setRolloutState(t, f, d)
	}
	p, err := m.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{NoBackup: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Plan.Close()
	result, err := m.Upgrade(t.Context(), p, p.Plan.Digest(), nil)
	if err != nil || result.Upgrade.To != f.release.Version() || readUpgradeRecord(t, f).State != "completed" {
		t.Fatal("transient rollout state refused a ready target", mode, err)
	}
}

func setRolloutState(t *testing.T, f fixture, d *appsv1.Deployment) {
	t.Helper()
	if err := f.client.Tracker().Update(appsv1.SchemeGroupVersion.WithResource("deployments"), d, "oberth"); err != nil {
		t.Fatal(err)
	}
}

func rolloutProgressDuration(mode string) time.Duration {
	switch mode {
	case "existing progress":
		return 34900 * time.Millisecond
	case "new progress":
		return 60 * time.Second
	case "completed rollout":
		return 0
	case "parent cancellation":
		return 15 * time.Second
	case "completed endpoint lag", "paused rollout":
		return 42 * time.Second
	case "paused resumes":
		return 80 * time.Second
	default:
		return 40 * time.Second
	}
}

func rolloutEndpointDelay(mode string) time.Duration {
	switch mode {
	case "completed endpoint lag", "paused rollout", "paused resumes":
		return rolloutProgressDuration(mode)
	default:
		return 0
	}
}

func assertRolloutProgressResult(t *testing.T, mode string, started time.Time, err error) {
	t.Helper()
	elapsed := (clock.RealClock{}).Since(started)
	want := rolloutProgressDuration(mode)
	if mode == "completed rollout" || rolloutEndpointDelay(mode) > 0 {
		if err != nil || elapsed != want {
			t.Fatal("inactive rollout deadline refused readiness", mode, err, elapsed, want)
		}
		return
	}
	if !errors.Is(err, context.DeadlineExceeded) || elapsed != want {
		t.Fatal("wrong native progress deadline", err, elapsed, want)
	}
	if mode != "parent cancellation" && !strings.Contains(err.Error(), "Server Deployment exceeded its progress deadline.") {
		t.Fatal("rollout cause missing", err)
	}
}

func delayedRolloutEndpoint(t *testing.T, f fixture, d *appsv1.Deployment, mode string) func(context.Context, installer.Profile) error {
	t.Helper()
	started := f.engine.Now()
	return func(ctx context.Context, _ installer.Profile) error {
		elapsed := f.engine.Now().Sub(started)
		if mode == "paused resumes" && elapsed >= 50*time.Second && d.Spec.Paused {
			d.Spec.Paused = false
			d.Generation++
			d.Status.ObservedGeneration = d.Generation - 1
			setRolloutState(t, f, d)
		}
		if elapsed >= rolloutEndpointDelay(mode) {
			d.Status.ObservedGeneration = d.Generation
			setRolloutState(t, f, d)
			return nil
		}
		return installer.NewProblem("tls", ctx.Err(), "transient rollout response")
	}
}
