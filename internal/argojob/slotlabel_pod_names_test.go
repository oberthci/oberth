package argojob

import (
	"testing"

	argoutil "github.com/argoproj/argo-workflows/v4/workflow/util"
	"github.com/oberthci/oberth/internal/nativebinding"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestScheduledMissingPodNameFormatFindsOwnedPod(t *testing.T) {
	for _, version := range []argoutil.PodNameVersion{argoutil.PodNameV1, argoutil.PodNameV2} {
		for _, consumer := range []string{"collection", "terminal-hold"} {
			t.Run(string(version)+"/"+consumer, func(t *testing.T) {
				checkScheduledPodLookup(t, version, consumer)
			})
		}
	}
}

func checkScheduledPodLookup(t *testing.T, version argoutil.PodNameVersion, consumer string) {
	t.Helper()
	localVersion := "v2"
	if version == argoutil.PodNameV2 {
		localVersion = "v1"
	}
	t.Setenv("POD_NAMES", localVersion)
	s, _, kube := pendingCollectionScan(t, "absent")
	e, w, p := s.executor, s.workflow, s.pods[0]
	w.Labels[nativebinding.NativeCronLabel] = "schedule-parent"
	n := w.Status.Nodes["n"]
	p.Name = argoutil.GeneratePodName(w.Name, n.Name, argoutil.GetTemplateFromNode(n), n.ID, version)
	if _, err := kube.CoreV1().Pods(w.Namespace).Create(t.Context(), p, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	var got *core.Pod
	var err error
	if consumer == "collection" {
		got, err = e.collectionPod(t.Context(), w, n, nil)
	} else {
		pass := &terminalHoldScan{tracking: &tracking{}, workflow: w, remaining: 1}
		got, _, err = e.terminalHoldPod(t.Context(), pass, n)
	}
	gets := 0
	for _, a := range kube.Actions() {
		if a.GetVerb() == "get" {
			gets++
		}
	}
	if gets > 2 {
		t.Fatal("Pod naming lookup exceeded two bounded candidates", gets)
	}
	if err != nil || got == nil || got.UID != p.UID {
		t.Fatal("missing annotation hid owned native Pod", p.Name, got, err)
	}
}

func TestScheduledPodNameLookupKeepsScopeAndOwnership(t *testing.T) {
	for _, kind := range []string{"foreign", "annotated", "ordinary"} {
		t.Run(kind, func(t *testing.T) {
			t.Setenv("POD_NAMES", "v2")
			s, _, kube := pendingCollectionScan(t, "absent")
			e, w, p := s.executor, s.workflow, s.pods[0]
			w.Labels[nativebinding.NativeCronLabel] = "schedule-parent"
			n := w.Status.Nodes["n"]
			p.Name = argoutil.GeneratePodName(w.Name, n.Name, argoutil.GetTemplateFromNode(n), n.ID, argoutil.PodNameV1)
			switch kind {
			case "foreign":
				p.OwnerReferences[0].UID = "foreign"
			case "annotated":
				if w.Annotations == nil {
					w.Annotations = map[string]string{}
				}
				w.Annotations["workflows.argoproj.io/pod-name-format"] = "v2"
			case "ordinary":
				delete(w.Labels, nativebinding.NativeCronLabel)
			}
			if _, err := kube.CoreV1().Pods(w.Namespace).Create(t.Context(), p, meta.CreateOptions{}); err != nil {
				t.Fatal(err)
			}
			got, err := e.lookupBoundPod(t.Context(), w, n)
			if got != nil || kind == "foreign" && err == nil || kind != "foreign" && err != nil {
				t.Fatal("Pod naming lookup escaped scope or ownership", got, err)
			}
		})
	}
}
