package installer_test

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/installer"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// The signed chart asks for digest b; the live server runs digest c but
// legitimately reports the same version (for example a same-version image correction).
func TestUpgradeDoesNotCompleteWrongImage(t *testing.T) {
	t.Parallel()
	for _, recovery := range []bool{false, true} {
		name := "ordinary"
		if recovery {
			name = "recovery"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) { wrongImageUpgrade(t, recovery) })
		})
	}
}

func wrongImageUpgrade(t *testing.T, recovery bool) {
	f, m := rolloutMaintenanceFixture(t)
	p, err := m.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{NoBackup: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Plan.Close()
	if recovery {
		f.engine.CheckEndpoint = func(context.Context, installer.Profile) error { return errors.New("interrupted") }
		if _, err = m.Upgrade(t.Context(), p, p.Plan.Digest(), nil); err == nil {
			t.Fatal("fixture did not interrupt")
		}
	}
	useVerifiedReadyEndpoint(t, f)
	if recovery {
		p, err = m.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{NoBackup: true})
		if err != nil {
			t.Fatal(err)
		}
		defer p.Plan.Close()
	}
	d := pendingWrongImage(t, f)
	if _, err = m.Upgrade(t.Context(), p, p.Plan.Digest(), nil); err == nil || readUpgradeRecord(t, f).State != "pending" {
		t.Fatal("wrong image completed upgrade", recovery, err)
	}
	if err := f.client.CoreV1().Pods("oberth").Delete(t.Context(), "oberth-wrong-image", metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	d.Status.UpdatedReplicas = 1
	d.Status.Conditions[0].Reason = "NewReplicaSetAvailable"
	setRolloutState(t, f, d)
	completeFailedRolloutWithVerifier(t, f, m)
}

func completeFailedRolloutWithVerifier(t *testing.T, f fixture, m installer.Maintenance) {
	t.Helper()
	before := len(f.charts.Applies)
	ready, err := m.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{NoBackup: true})
	if err != nil {
		t.Fatal("target image could not recover", err)
	}
	defer ready.Plan.Close()
	result, err := m.Upgrade(t.Context(), ready, ready.Plan.Digest(), nil)
	if err != nil || readUpgradeRecord(t, f).State != "completed" || len(f.charts.Applies) != before || !strings.Contains(result.Next, "Upgrade completed") {
		t.Fatal("target image did not complete recovery", err, result.Next)
	}
}

func pendingWrongImage(t *testing.T, f fixture) *appsv1.Deployment {
	t.Helper()
	d := serverRolloutFixture(t, f, 40)
	d.Status.UpdatedReplicas = 0
	setRolloutState(t, f, d)
	image := "registry.example/oberth@sha256:" + strings.Repeat("c", 64)
	_, err := f.client.CoreV1().Pods("oberth").Create(t.Context(), &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "oberth-wrong-image", Namespace: "oberth", Labels: map[string]string{"app": "oberth"}},
		Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "server", Image: image}}},
		Status:     corev1.PodStatus{Phase: corev1.PodRunning, Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}, ContainerStatuses: []corev1.ContainerStatus{{Name: "server", Ready: true, Image: image, ImageID: "containerd://sha256:" + strings.Repeat("c", 64), State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}}}},
	}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func useVerifiedReadyEndpoint(t *testing.T, f fixture) {
	t.Helper()
	config := serverTLS(t, f)
	var workers sync.WaitGroup
	t.Cleanup(workers.Wait)
	verifier := installer.EndpointVerifier{Now: config.Time, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		client, remote := net.Pipe()
		workers.Go(func() {
			serveTLSCase(ctx, remote, config, tlsCase{status: http.StatusOK, body: `{"ready":true,"version":"` + f.release.Version() + `"}`})
		})
		return client, nil
	}}
	f.engine.CheckEndpoint = func(ctx context.Context, profile installer.Profile) error {
		profile.ServerURL = "https://server.oberth.ci"
		return verifier.Verify(ctx, profile)
	}
}

func TestUpgradeCancellationKeepsRecovery(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		f, m := rolloutMaintenanceFixture(t)
		serverRolloutFixture(t, f, 40)
		p, err := m.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{NoBackup: true})
		if err != nil {
			t.Fatal(err)
		}
		defer p.Plan.Close()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go func() { <-time.NewTimer(15 * time.Second).C; cancel() }()
		started := f.engine.Now()
		f.engine.CheckEndpoint = func(context.Context, installer.Profile) error { return installer.NewProblem("tls", nil, "") }
		_, err = m.Upgrade(ctx, p, p.Plan.Digest(), nil)
		if !errors.Is(err, context.Canceled) || f.engine.Now().Sub(started) != 15*time.Second || readUpgradeRecord(t, f).State != "pending" {
			t.Fatal("cancellation lost recoverability", err)
		}
		completeFailedRollout(t, f, m, f.release)
	})
}

func TestUpgradeWaitsForReviewedImageReady(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, m := rolloutMaintenanceFixture(t)
		d, pod := imageEvidence(t, f)
		seconds := int32(40)
		d.Spec.ProgressDeadlineSeconds = &seconds
		d.Status.UpdatedReplicas = 0
		setRolloutState(t, f, d)
		target := pod.Spec.Containers[0].Image
		pod.Spec.Containers[0].Image = "registry.example/oberth@sha256:" + strings.Repeat("c", 64)
		pod.Status.ContainerStatuses[0].ImageID = pod.Spec.Containers[0].Image
		saveImagePod(t, f, pod)
		p, err := m.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{NoBackup: true})
		if err != nil {
			t.Fatal(err)
		}
		defer p.Plan.Close()
		started := f.engine.Now()
		f.engine.Pause = f.reviewedImageArrival(t, d, pod, target)
		before := len(f.charts.Applies)
		result, err := m.Upgrade(t.Context(), p, p.Plan.Digest(), nil)
		if err != nil || f.engine.Now().Sub(started) != 30*time.Second || result.Upgrade.To != f.release.Version() || readUpgradeRecord(t, f).State != "completed" || len(f.charts.Applies) != before+1 {
			t.Fatal("target image did not finish in one upgrade", err, f.engine.Now().Sub(started))
		}
	})
}

func (f fixture) reviewedImageArrival(t *testing.T, d *appsv1.Deployment, pod *corev1.Pod, target string) func(context.Context) error {
	started := f.engine.Now()
	changed := false
	return func(ctx context.Context) error {
		timer := time.NewTimer(250 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
		}
		if changed || f.engine.Now().Sub(started) < 30*time.Second {
			return nil
		}
		changed = true
		d.Status.UpdatedReplicas = 1
		d.Status.Conditions = []appsv1.DeploymentCondition{{Type: appsv1.DeploymentProgressing, Status: corev1.ConditionTrue, Reason: "NewReplicaSetAvailable"}}
		setRolloutState(t, f, d)
		pod.Spec.Containers[0].Image = target
		pod.Status.ContainerStatuses[0].ImageID = target
		_, err := f.client.CoreV1().Pods("oberth").Update(ctx, pod, metav1.UpdateOptions{})
		return err
	}
}

func TestUpgradeRequiresRunningReadyImage(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"template", "pod image", "running image", "pod unready", "container unready", "container waiting", "pod pending", "terminating", "missing pod", "stale generation", "old replicas", "extra old runtime"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) { requireImageEvidence(t, mode) })
		})
	}
}

func requireImageEvidence(t *testing.T, mode string) {
	f, m := rolloutMaintenanceFixture(t)
	f.engine.Timeout = time.Second
	d, pod := imageEvidence(t, f)
	mutateDeploymentEvidence(d, mode)
	mutatePodEvidence(pod, mode, f.engine.Now())
	setRolloutState(t, f, d)
	saveIncompleteEvidence(t, f, pod, mode)
	p, err := m.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{NoBackup: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Plan.Close()
	_, err = m.Upgrade(t.Context(), p, p.Plan.Digest(), nil)
	if !errors.Is(err, context.DeadlineExceeded) || readUpgradeRecord(t, f).State != "pending" {
		t.Fatal("incomplete image evidence completed upgrade", mode, err)
	}
}

func imageEvidence(t *testing.T, f fixture) (*appsv1.Deployment, *corev1.Pod) {
	t.Helper()
	d, err := f.client.AppsV1().Deployments("oberth").Get(t.Context(), "oberth", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	pod, err := f.client.CoreV1().Pods("oberth").Get(t.Context(), "oberth-server", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return d, pod
}

func saveImagePod(t *testing.T, f fixture, pod *corev1.Pod) {
	t.Helper()
	if err := f.client.Tracker().Update(corev1.SchemeGroupVersion.WithResource("pods"), pod, "oberth"); err != nil {
		t.Fatal(err)
	}
}

func mutateDeploymentEvidence(d *appsv1.Deployment, mode string) {
	switch mode {
	case "template":
		d.Spec.Template.Spec.Containers[0].Image = "registry.example/oberth@sha256:" + strings.Repeat("c", 64)
	case "stale generation":
		d.Status.ObservedGeneration = 0
	case "old replicas":
		d.Status.UpdatedReplicas = 0
	}
}

func mutatePodEvidence(pod *corev1.Pod, mode string, now time.Time) {
	wrong := "registry.example/oberth@sha256:" + strings.Repeat("c", 64)
	switch mode {
	case "pod image":
		pod.Spec.Containers[0].Image = wrong
	case "running image":
		pod.Status.ContainerStatuses[0].ImageID = wrong
	case "pod unready":
		pod.Status.Conditions[0].Status = corev1.ConditionFalse
	case "container unready":
		pod.Status.ContainerStatuses[0].Ready = false
	case "container waiting":
		pod.Status.ContainerStatuses[0].State.Running = nil
	case "pod pending":
		pod.Status.Phase = corev1.PodPending
	case "terminating":
		deletion := metav1.NewTime(now)
		pod.DeletionTimestamp = &deletion
	}
}

func saveIncompleteEvidence(t *testing.T, f fixture, pod *corev1.Pod, mode string) {
	t.Helper()
	saveImagePod(t, f, pod)
	if mode == "missing pod" {
		if err := f.client.CoreV1().Pods("oberth").Delete(t.Context(), pod.Name, metav1.DeleteOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	if mode == "extra old runtime" {
		extra := pod.DeepCopy()
		extra.Name = "oberth-old-runtime"
		mutatePodEvidence(extra, "running image", f.engine.Now())
		if _, err := f.client.CoreV1().Pods("oberth").Create(t.Context(), extra, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
}
