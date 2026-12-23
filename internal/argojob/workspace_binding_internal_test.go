package argojob

import (
	"errors"
	"testing"

	"github.com/oberthci/oberth/internal/nativebinding"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	ktest "k8s.io/client-go/testing"
)

func TestWorkspaceAdmissionBindingReaderConfirmsPVCIdentity(t *testing.T) {
	for _, mode := range []string{"bound", "unbound", "missing claim", "missing volume", "wrong uid", "wrong namespace", "claim read failure", "volume read failure"} {
		t.Run(mode, func(t *testing.T) {
			kube := admissionBoundClient(mode)
			e := newTestExecutor(t, Config{VolumeClaims: kube.CoreV1().PersistentVolumeClaims("ci"), Volumes: kube.CoreV1().PersistentVolumes()})
			hook := e.Hooks(nativebinding.Preparation{}).BoundVolume
			if hook == nil {
				t.Fatal("live admission has no binding reader")
			}
			got, err := hook(t.Context(), "cache")
			wantError := mode != "bound" && mode != "unbound" && mode != "missing claim"
			if (err != nil) != wantError || (got != nil) != (mode == "bound") {
				t.Fatal("unconfirmed binding used", got, err)
			}
		})
	}
}

func admissionBoundClient(mode string) *fake.Clientset {
	claim := &core.PersistentVolumeClaim{ObjectMeta: meta.ObjectMeta{Name: "cache", Namespace: "ci", UID: "claim-uid"}, Spec: core.PersistentVolumeClaimSpec{VolumeName: "disk"}}
	pv := &core.PersistentVolume{ObjectMeta: meta.ObjectMeta{Name: "disk"}, Spec: core.PersistentVolumeSpec{ClaimRef: &core.ObjectReference{Name: "cache", Namespace: "ci", UID: "claim-uid"}}}
	if mode == "unbound" {
		claim.Spec.VolumeName = ""
	}
	if mode == "wrong uid" {
		pv.Spec.ClaimRef.UID = "old-uid"
	}
	if mode == "wrong namespace" {
		pv.Spec.ClaimRef.Namespace = "other"
	}
	var objects []runtime.Object
	if mode != "missing claim" {
		objects = append(objects, claim)
	}
	if mode != "missing volume" {
		objects = append(objects, pv)
	}
	kube := fake.NewClientset(objects...)
	if mode == "claim read failure" || mode == "volume read failure" {
		resource := "persistentvolumeclaims"
		if mode == "volume read failure" {
			resource = "persistentvolumes"
		}
		kube.PrependReactor("get", resource, func(ktest.Action) (bool, runtime.Object, error) { return true, nil, errors.New("reader unavailable") })
	}
	return kube
}
