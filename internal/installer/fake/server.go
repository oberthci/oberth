package fake

import (
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	kubefake "k8s.io/client-go/kubernetes/fake"
)

// Server supplies native readiness evidence for fixtures whose chart and endpoint
// ports already represent a successful rollout. Tests can replace either object.
func Server(client *kubefake.Clientset, namespace, image string) {
	labels := map[string]string{"app": "oberth"}
	spec := corev1.PodSpec{Containers: []corev1.Container{{Name: "server", Image: image}}}
	objects := []runtime.Object{
		&appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "oberth", Namespace: namespace, Generation: 1},
			Spec:   appsv1.DeploymentSpec{Selector: &metav1.LabelSelector{MatchLabels: labels}, Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: labels}, Spec: spec}},
			Status: appsv1.DeploymentStatus{ObservedGeneration: 1, Replicas: 1, UpdatedReplicas: 1, AvailableReplicas: 1, ReadyReplicas: 1}},
		&corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "oberth-server", Namespace: namespace, Labels: labels}, Spec: spec,
			Status: corev1.PodStatus{Phase: corev1.PodRunning, Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}, ContainerStatuses: []corev1.ContainerStatus{{Name: "server", Image: image, Ready: true, State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}}}}},
	}
	for _, object := range objects {
		if err := client.Tracker().Add(object); err != nil {
			panic(err)
		}
	}
}
