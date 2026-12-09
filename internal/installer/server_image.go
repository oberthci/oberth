package installer

import (
	"context"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// checkServerImage joins the signed chart digest to native rollout and running
// Pod evidence. Endpoint readiness alone cannot distinguish same-version images.
func (e *Engine) checkServerImage(ctx context.Context, namespace, digest string) error {
	pending := described("starting", nil, "The reviewed server image is not running and Ready.")
	d, err := e.Cluster.Client.AppsV1().Deployments(namespace).Get(ctx, "oberth", metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return pending
	}
	if err != nil {
		return problem("cluster", err)
	}
	if digest == "" || !rolledOut(d) || d.Spec.Selector == nil || !serverImage(d.Spec.Template.Spec, digest) {
		return pending
	}
	selector, err := metav1.LabelSelectorAsSelector(d.Spec.Selector)
	if err != nil {
		return problem("cluster", err)
	}
	pods, err := e.Cluster.Client.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: selector.String()})
	if err != nil {
		return problem("cluster", err)
	}
	if !serverPodsReady(pods.Items, digest) {
		return pending
	}
	return nil
}

func serverPodsReady(pods []corev1.Pod, digest string) bool {
	ready := false
	for _, pod := range pods {
		if pod.Status.Phase == corev1.PodSucceeded || pod.Status.Phase == corev1.PodFailed {
			continue
		}
		if !serverImage(pod.Spec, digest) || !serverImageReady(pod, digest) {
			return false
		}
		if pod.DeletionTimestamp == nil {
			ready = true
		}
	}
	return ready
}

func serverImage(spec corev1.PodSpec, digest string) bool {
	for _, container := range spec.Containers {
		if container.Name == "server" {
			return imageAtDigest(container.Image, digest)
		}
	}
	return false
}

func serverImageReady(pod corev1.Pod, digest string) bool {
	if pod.Status.Phase != corev1.PodRunning {
		return false
	}
	for _, condition := range pod.Status.Conditions {
		if condition.Type != corev1.PodReady || condition.Status != corev1.ConditionTrue {
			continue
		}
		for _, container := range pod.Status.ContainerStatuses {
			if container.Name == "server" {
				return container.Ready && container.State.Running != nil && imageAtDigest(container.ImageID, digest)
			}
		}
	}
	return false
}

func imageAtDigest(image, digest string) bool {
	return strings.HasSuffix(image, "@"+digest)
}

// A request for a newer release must verify the interrupted release's own
// authenticated chart before using it as the source of the next upgrade.
func (m Maintenance) confirmTargetImage(ctx context.Context, r Record, target Release) error {
	if target.Version() != r.TargetVersion {
		if m.ReleaseFiles == nil {
			return problem("release", nil)
		}
		files, err := m.ReleaseFiles(ctx, r.TargetVersion)
		if err != nil {
			return err
		}
		target, err = LoadRelease(ctx, files, r.TargetVersion)
		if err != nil {
			return err
		}
	}
	if !target.Verified() || target.schema() != r.TargetSchema {
		return problem("release", nil)
	}
	digest, _ := target.chart.Values["imageDigest"].(string)
	return m.Engine.checkServerImage(ctx, r.Namespace, digest)
}
