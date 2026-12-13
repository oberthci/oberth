package installer_test

import (
	"fmt"
	"strings"
	"testing"

	installfake "github.com/oberthci/oberth/internal/installer/fake"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	ktest "k8s.io/client-go/testing"
)

func TestNodePortDryRunRefreshesListedService(t *testing.T) {
	f := setup(t)
	if _, err := f.client.CoreV1().Namespaces().Create(t.Context(), &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: "oberth"}}, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	s := &core.Service{ObjectMeta: meta.ObjectMeta{Name: "oberth", Namespace: "oberth", UID: "service", ResourceVersion: "1", Labels: map[string]string{"app.kubernetes.io/managed-by": "Helm"}, Annotations: map[string]string{"meta.helm.sh/release-name": "oberth", "meta.helm.sh/release-namespace": "oberth"}}, Spec: core.ServiceSpec{Type: core.ServiceTypeNodePort}}
	if _, err := f.client.CoreV1().Services("oberth").Create(t.Context(), s, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	calls := 0
	f.client.PrependReactor("update", "services", func(a ktest.Action) (bool, runtime.Object, error) {
		calls++
		if !installfake.DryRunService(a) {
			t.Fatal("retry lost dry-run", a)
		}
		if calls == 1 {
			fresh := s.DeepCopy()
			fresh.ResourceVersion = "2"
			fresh.Annotations["concurrent"] = "preserved"
			if err := f.client.Tracker().Update(core.SchemeGroupVersion.WithResource("services"), fresh, "oberth"); err != nil {
				t.Fatal(err)
			}
			return true, nil, apierrors.NewConflict(schema.GroupResource{Resource: "services"}, s.Name, fmt.Errorf("service changed"))
		}
		got := a.(ktest.UpdateAction).GetObject().(*core.Service)
		if got.ResourceVersion != "2" || got.Annotations["concurrent"] != "preserved" {
			t.Fatal("service retry overwrote fresh metadata", got.ObjectMeta)
		}
		return true, got, nil
	})
	f.client.ClearActions()
	p, err := f.engine.Prepare(t.Context(), f.release, f.choices)
	if err != nil {
		t.Fatal("stale Service stopped preflight", err)
	}
	p.Close()
	if calls != 2 {
		t.Fatal("service retry not selective", calls)
	}
	assertNoInstallWrites(t, f)
}

func TestNodePortDryRunValidatesCreateAfterServiceDisappears(t *testing.T) {
	f := setup(t)
	if _, err := f.client.CoreV1().Namespaces().Create(t.Context(), &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: "oberth"}}, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	service := &core.Service{ObjectMeta: meta.ObjectMeta{Name: "oberth", Namespace: "oberth", UID: "service", ResourceVersion: "1", Labels: map[string]string{"app.kubernetes.io/managed-by": "Helm"}, Annotations: map[string]string{"meta.helm.sh/release-name": "oberth", "meta.helm.sh/release-namespace": "oberth"}}, Spec: core.ServiceSpec{Type: core.ServiceTypeNodePort}}
	if _, err := f.client.CoreV1().Services("oberth").Create(t.Context(), service, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	f.client.PrependReactor("update", "services", func(ktest.Action) (bool, runtime.Object, error) {
		if err := f.client.Tracker().Delete(core.SchemeGroupVersion.WithResource("services"), "oberth", "oberth"); err != nil {
			t.Fatal(err)
		}
		return true, nil, apierrors.NewNotFound(schema.GroupResource{Resource: "services"}, "oberth")
	})
	creates := 0
	f.client.PrependReactor("create", "services", func(a ktest.Action) (bool, runtime.Object, error) {
		creates++
		if !installfake.DryRunService(a) {
			t.Fatal("disappearance created a persistent probe")
		}
		probe := a.(ktest.CreateAction).GetObject().(*core.Service)
		if probe.UID != "" || probe.ResourceVersion != "" || probe.GenerateName == "" {
			t.Fatal("create reused deleted identity", probe.ObjectMeta)
		}
		return true, nil, fmt.Errorf("port validation refused")
	})
	f.client.ClearActions()
	_, err := f.engine.Prepare(t.Context(), f.release, f.choices)
	if err == nil || !strings.Contains(err.Error(), "port validation refused") || creates != 1 {
		t.Fatal("deleted Service bypassed API port validation", creates, err)
	}
	assertNoInstallWrites(t, f)
}
