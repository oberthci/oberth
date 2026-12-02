package argojob

import (
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestAssistCollectionCarriesFinalExitAndRole(t *testing.T) {
	node := wf.NodeStatus{ID: "n", Name: "run", Type: wf.NodeTypePod, TemplateName: "leaf", Phase: wf.NodeSucceeded}
	w := &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: "run", Namespace: "ci", UID: "uid"}, Spec: wf.WorkflowSpec{Entrypoint: "leaf", Templates: []wf.Template{{Name: "leaf", Container: &core.Container{}}}}, Status: wf.WorkflowStatus{Nodes: wf.Nodes{node.ID: node}}}
	pod := &core.Pod{ObjectMeta: meta.ObjectMeta{Name: "pod", Namespace: "ci", UID: "pod-uid", Labels: map[string]string{"workflows.argoproj.io/workflow": "run"}, Annotations: map[string]string{"workflows.argoproj.io/node-id": "n", "workflows.argoproj.io/node-name": "run"}, OwnerReferences: []meta.OwnerReference{{APIVersion: "argoproj.io/v1alpha1", Kind: "Workflow", Name: "run", UID: "uid", Controller: new(true)}}}, Spec: core.PodSpec{Containers: []core.Container{{Name: "main"}}}, Status: core.PodStatus{ContainerStatuses: []core.ContainerStatus{{Name: "main", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{ExitCode: 7}}}}}}
	scan := collectionScan{executor: &Executor{}, workflow: w, pods: []*core.Pod{pod}, paths: indexPaths(w)}
	if err := scan.node(t.Context(), node); err != nil {
		t.Fatal(err)
	}
	if len(scan.entries) != 1 || !scan.entries[0].Main || scan.entries[0].FinalExit == nil || *scan.entries[0].FinalExit != 7 {
		t.Fatal("collection lost final exit or authored attribution", scan.entries)
	}
}
