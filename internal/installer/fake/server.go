package fake

import (
	"context"
	"strings"

	"github.com/oberthci/oberth/internal/installer"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	kubefake "k8s.io/client-go/kubernetes/fake"
)

// Server supplies native readiness evidence for fixtures whose chart and endpoint
// ports already represent a successful rollout. Tests can replace either object.
func Server(client *kubefake.Clientset, namespace, image string) {
	repository, _, _ := strings.Cut(image, "@")
	labels := map[string]string{"app": "oberth"}
	spec := corev1.PodSpec{Containers: []corev1.Container{{Name: "server", Image: image}}}
	objects := []runtime.Object{
		&appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "oberth", Namespace: namespace, Generation: 1},
			Spec:   appsv1.DeploymentSpec{Selector: &metav1.LabelSelector{MatchLabels: labels}, Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: labels}, Spec: spec}},
			Status: appsv1.DeploymentStatus{ObservedGeneration: 1, Replicas: 1, UpdatedReplicas: 1, AvailableReplicas: 1, ReadyReplicas: 1}},
		&corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "oberth-server", Namespace: namespace, Labels: labels}, Spec: spec,
			Status: corev1.PodStatus{Phase: corev1.PodRunning, Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}, ContainerStatuses: []corev1.ContainerStatus{{Name: "server", Image: repository + ":fixture", ImageID: image, Ready: true, State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}}}}},
	}
	for _, object := range objects {
		if err := client.Tracker().Add(object); err != nil {
			panic(err)
		}
	}
}

// A verified fake chart apply supplies a ready server only when a test has not
// already supplied native rollout state. Fresh local-install fixtures stay empty.
func (c *Chart) applyServer(ctx context.Context, r installer.ChartRequest) error {
	if c.Client != nil && !r.Local {
		if _, err := c.Client.AppsV1().Deployments(r.Namespace).Get(ctx, "oberth", metav1.GetOptions{}); apierrors.IsNotFound(err) {
			repository, _ := r.Chart.Values["imageRepository"].(string)
			digest, _ := r.Chart.Values["imageDigest"].(string)
			Server(c.Client, r.Namespace, repository+"@"+digest)
		} else if err != nil {
			return err
		}
	}
	return nil
}
