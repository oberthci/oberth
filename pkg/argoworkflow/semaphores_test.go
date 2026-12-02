package argoworkflow

import (
	"strings"
	"testing"

	wfv1 "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	corev1 "k8s.io/api/core/v1"
)

func TestSemaphoresRefusedInEveryCarrier(t *testing.T) {
	t.Parallel()
	for _, mode := range []admissioncontract.Mode{admissioncontract.ModeSubmit, admissioncontract.ModeInspect} {
		for _, carrier := range mutexCarriers() {
			for name, sem := range semaphoreVariants() {
				t.Run(string(mode)+"/"+carrier.name+"/"+name, func(t *testing.T) {
					d := checkDocument{wf: simpleWorkflow(), request: requestFor(t, simpleWorkflow()), hooks: identityHooks()}
					d.request.Mode, d.request.IdentityRequest.Mode = mode, mode
					d.request.Grants = []admissioncontract.GrantEvidence{clusterGrant("main", "configmap", "limits")}
					d.hooks.OfflineValidation = mode == admissioncontract.ModeInspect
					if d.hooks.OfflineValidation {
						d.request.Repository = ""
					}
					s := &wfv1.Synchronization{Mutexes: []*wfv1.Mutex{{Name: "forge/org/repo/publish"}}, Semaphores: []*wfv1.SemaphoreRef{sem}}
					carrier.set(t, &d, s)
					assertMutexAdmission(t, &d, "semaphore", carrier.path+".synchronization.semaphores[0]")
				})
			}
		}
	}
}

func semaphoreVariants() map[string]*wfv1.SemaphoreRef {
	configMap := func(name string) *wfv1.SemaphoreRef {
		return &wfv1.SemaphoreRef{ConfigMapKeyRef: &corev1.ConfigMapKeySelector{LocalObjectReference: corev1.LocalObjectReference{Name: name}, Key: "go"}}
	}
	return map[string]*wfv1.SemaphoreRef{
		"reserved configmap": configMap("oberth-sync-limits"),
		"ordinary configmap": configMap("limits"),
		"database":           {Database: &wfv1.SyncDatabaseRef{Key: "capacity"}},
		"empty":              {},
	}
}

func TestSemaphoreRefusalExplainsNativeControls(t *testing.T) {
	t.Parallel()
	for code, m := range messages() {
		if strings.Contains(m.remedy, "oberth-sync-limits") {
			t.Fatal("refusal recommends a shared semaphore", code, m)
		}
	}
	m := messages()["semaphore"]
	if m.reason != "semaphores are not admitted" || m.remedy != "Use resource requests and affinity for capacity; use a repository mutex for exclusive access." || len(m.reason) > 80 || len(m.remedy) > 120 {
		t.Fatal("semaphore refusal must name native controls within bounds", m)
	}
}
