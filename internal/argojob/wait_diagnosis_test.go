package argojob

import (
	"strconv"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
)

func TestWaitFailureKeepsAuthoredExitSources(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		kind, name string
		template   wf.Template
	}{
		{"container", "main", wf.Template{Container: &core.Container{}}},
		{"script", "main", wf.Template{Script: &wf.ScriptTemplate{}}},
		{"containerSet", "compile", wf.Template{ContainerSet: &wf.ContainerSetTemplate{Containers: []wf.ContainerNode{{Container: core.Container{Name: "compile"}}, {Container: core.Container{Name: "test"}}}}}},
	} {
		for _, ownExit := range []int32{0, 7} {
			t.Run(tc.kind+"/"+strconv.Itoa(int(ownExit)), func(t *testing.T) {
				pod := &core.Pod{Status: core.PodStatus{ContainerStatuses: []core.ContainerStatus{
					{Name: tc.name, State: core.ContainerState{Terminated: &core.ContainerStateTerminated{ExitCode: ownExit}}},
					{Name: "wait", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{ExitCode: 64}}},
					{Name: "test", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{}}},
				}}}
				d := diagnose(wf.NodeStatus{Phase: wf.NodeError}, pod, false, &tc.template)
				assertWaitExitSource(t, d, tc.name, ownExit)
			})
		}
	}
}

func assertWaitExitSource(t *testing.T, d diagnosis, name string, ownExit int32) {
	t.Helper()
	if d.exit == nil || *d.exit != int(ownExit) {
		t.Fatal("wait replaced authored exit", d)
	}
	if ownExit == 0 {
		if d.reason != reasonWaitFailed || d.container != "wait" || d.class != stepmodel.FailureUnknown || !strings.Contains(d.detail, "64") || strings.Contains(d.detail, "Exit code: 0") {
			t.Fatal("wait failure diagnosis missing", d)
		}
		return
	}
	if d.reason != "exited with code 7" || d.container != name || d.class != stepmodel.FailureAuthor {
		t.Fatal("wait hid authored failure", d)
	}
}

func TestWaitFailureWithoutAuthoredExitRetainsWaitEvidence(t *testing.T) {
	pod := &core.Pod{Status: core.PodStatus{ContainerStatuses: []core.ContainerStatus{{Name: "wait", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{ExitCode: 64}}}}}}
	d := diagnose(wf.NodeStatus{Phase: wf.NodeError}, pod, false, &wf.Template{Container: &core.Container{}})
	if d.exit == nil || *d.exit != 64 || d.reason != reasonWaitFailed || !strings.Contains(d.detail, "64") {
		t.Fatal("unavailable command exit erased wait evidence", d)
	}
}
