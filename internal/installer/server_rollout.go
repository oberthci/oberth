package installer

import (
	"context"
	"fmt"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// serverRollout follows the Deployment controller's progress deadline during an upgrade.
type serverRollout struct {
	namespace string
	started   time.Time
	deadline  time.Time
}

func (e *Engine) checkServerRollout(ctx context.Context, r *serverRollout) error {
	if r == nil {
		return nil
	}
	r.deadline = time.Time{}
	d, err := e.Cluster.Client.AppsV1().Deployments(r.namespace).Get(ctx, "oberth", metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		// The chart may not have created the Deployment yet.
		return nil
	}
	if err != nil {
		return problem("cluster", err)
	}
	progress, err := deploymentProgress(d, r.started)
	if err != nil {
		return err
	}
	if d.Spec.Paused || d.Spec.ProgressDeadlineSeconds == nil || progress.IsZero() {
		// Inactive time does not consume the next progress window.
		r.started = e.Now()
		return nil
	}
	r.deadline = progress.Add(time.Duration(*d.Spec.ProgressDeadlineSeconds) * time.Second)
	if !e.Now().Before(r.deadline) {
		return serverRolloutDeadline()
	}
	return nil
}

func serverRolloutDeadline() error {
	return described("server-rollout", context.DeadlineExceeded, "Server Deployment exceeded its progress deadline.")
}

func rolloutContext(ctx context.Context, r *serverRollout) (context.Context, context.CancelFunc) {
	if r != nil && !r.deadline.IsZero() {
		return context.WithDeadline(ctx, r.deadline)
	}
	return ctx, func() {}
}

func deploymentProgress(d *appsv1.Deployment, started time.Time) (time.Time, error) {
	if d.Status.ObservedGeneration < d.Generation {
		return started, nil
	}
	for _, c := range d.Status.Conditions {
		if c.Type != appsv1.DeploymentProgressing {
			continue
		}
		if c.Status == corev1.ConditionFalse {
			return started, described("server-rollout", nil, fmt.Sprintf("Deployment oberth: %s: %s", c.Reason, c.Message))
		}
		if c.Status == corev1.ConditionTrue && c.Reason == "NewReplicaSetAvailable" {
			return time.Time{}, nil
		}
		if !c.LastUpdateTime.IsZero() {
			started = c.LastUpdateTime.Time
		}
	}
	return started, nil
}

func (e *Engine) checkRolloutDeadline(ctx context.Context, r *serverRollout) error {
	if r == nil || r.deadline.IsZero() || e.Now().Before(r.deadline) {
		return nil
	}
	return e.checkServerRollout(ctx, r)
}
