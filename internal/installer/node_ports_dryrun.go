package installer

import (
	"context"
	"errors"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	typedcore "k8s.io/client-go/kubernetes/typed/core/v1"
)

func (e *Engine) dryRunNodePorts(ctx context.Context, c Choices, services *corev1.ServiceList) error {
	service := servicePortProbe(c.Namespace, nil)
	update := false
	for _, existing := range services.Items {
		if existing.Namespace == c.Namespace && existing.Name == "oberth" && ownedByRelease(&existing, c.Namespace) {
			service = existing.DeepCopy()
			update = true
			break
		}
	}
	service.Spec.Ports = []corev1.ServicePort{
		{Name: "https", Protocol: corev1.ProtocolTCP, Port: int32(c.HTTPSServicePort), TargetPort: intstr.FromInt(8443), NodePort: int32(c.HTTPSNodePort)},
		{Name: "ssh", Protocol: corev1.ProtocolTCP, Port: sshServicePort, TargetPort: intstr.FromInt(sshServicePort), NodePort: int32(c.SSHNodePort)},
	}
	_, err := e.Cluster.Client.CoreV1().Namespaces().Get(ctx, c.Namespace, metav1.GetOptions{})
	// A dry-run create uses default until the chosen server namespace exists.
	if apierrors.IsNotFound(err) {
		service.Namespace = "default"
	} else if err != nil {
		return problem("cluster", err)
	}
	api := e.Cluster.Client.CoreV1().Services(service.Namespace)
	if update {
		return updateServiceDryRun(ctx, api, service, c.Namespace)
	}
	_, err = api.Create(ctx, service, metav1.CreateOptions{DryRun: []string{metav1.DryRunAll}})
	if err != nil {
		return serviceDryRunError(err, false)
	}
	return nil
}

func updateServiceDryRun(ctx context.Context, api typedcore.ServiceInterface, service *corev1.Service, namespace string) error {
	missing := false
	err := updateListedObject(ctx, service, listedUpdate[*corev1.Service]{
		read: func(ctx context.Context) (*corev1.Service, error) {
			current, readErr := api.Get(ctx, service.Name, metav1.GetOptions{})
			missing = apierrors.IsNotFound(readErr)
			return current, readErr
		},
		owned: func(current *corev1.Service) bool { return ownedByRelease(current, namespace) },
		write: func(ctx context.Context, current *corev1.Service) error {
			current = current.DeepCopy()
			current.Spec.Ports = service.Spec.Ports
			_, writeErr := api.Update(ctx, current, metav1.UpdateOptions{DryRun: []string{metav1.DryRunAll}})
			return writeErr
		},
	})
	update := true
	if err == nil && missing {
		update = false
		_, err = api.Create(ctx, servicePortProbe(service.Namespace, service.Spec.Ports), metav1.CreateOptions{DryRun: []string{metav1.DryRunAll}})
	}
	if err == nil {
		return nil
	}
	failure := serviceDryRunError(err, update)
	var refusal *Problem
	if errors.As(failure, &refusal) {
		copy := *refusal
		copy.Detail = fmt.Sprintf("Step: check Service ports\nObject: Service %s/%s\nCause: %s\nChanges: none; dry-run only.", service.Namespace, service.Name, refusal.Detail)
		return &copy
	}
	return failure
}

func servicePortProbe(namespace string, ports []corev1.ServicePort) *corev1.Service {
	return &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{GenerateName: "oberth-port-check-", Namespace: namespace},
		Spec:       corev1.ServiceSpec{Type: corev1.ServiceTypeNodePort, Ports: ports},
	}
}

func serviceDryRunError(err error, update bool) error {
	if apierrors.IsForbidden(err) {
		if update {
			return problem("service-update", err)
		}
		return problem("service-create", err)
	}
	var status apierrors.APIStatus
	if apierrors.IsInvalid(err) && errors.As(err, &status) && status.Status().Details != nil {
		for _, cause := range status.Status().Details.Causes {
			if strings.HasSuffix(cause.Field, ".nodePort") {
				return problem("node-port-api", err)
			}
		}
	}
	return problem("cluster", err)
}
