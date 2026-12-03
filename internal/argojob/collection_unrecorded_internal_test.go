package argojob

import (
	"context"
	"io"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/runlog"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type unrecordedLogPods struct {
	Pods
	pod       *core.Pod
	opens     int
	afterOpen func()
}

func (p *unrecordedLogPods) Get(context.Context, string, meta.GetOptions) (*core.Pod, error) {
	return p.pod.DeepCopy(), nil
}

func (p *unrecordedLogPods) Logs(context.Context, string, core.PodLogOptions) (io.ReadCloser, error) {
	p.opens++
	if p.afterOpen != nil {
		p.afterOpen()
	}
	return io.NopCloser(strings.NewReader("diagnostic output\n")), nil
}

func TestUnrecordedCollectionLogBinding(t *testing.T) {
	for _, version := range []string{"", "snapshot-1"} {
		t.Run("offload="+version, func(t *testing.T) {
			for _, field := range []string{"valid", "public", "live-workflow", "uid", "owner", "namespace", "container", "node-name", "replacement-after-open"} {
				t.Run(field, func(t *testing.T) {
					checkUnrecordedCollectionLogBinding(t, field, version)
				})
			}
		})
	}
}

func checkUnrecordedCollectionLogBinding(t *testing.T, field, version string) {
	t.Helper()
	s, _, _ := pendingCollectionScan(t, "pending")
	p := s.pods[0]
	delete(s.workflow.Status.Nodes, "n")
	s.workflow.Status.OffloadNodeStatusVersion = version
	entry := runlog.ContainerLog{NodeID: p.Annotations["workflows.argoproj.io/node-id"], PodUID: string(p.UID), PodName: p.Name, Namespace: p.Namespace, Container: "main"}
	pods := &unrecordedLogPods{pod: p}
	s.executor.config.Pods = pods
	pods.configure(field, s.workflow, &entry)
	stream, err := s.executor.openLog(t.Context(), s.binding, entry, logReadOptions{collection: field != "public"})
	if stream != nil {
		defer func() {
			if err := stream.Close(); err != nil {
				t.Error(err)
			}
		}()
	}
	if field == "valid" {
		if err != nil || stream == nil || pods.opens != 1 {
			t.Fatal("owned terminal source was refused", err, pods.opens)
		}
		return
	}
	wantOpens := 0
	if field == "replacement-after-open" {
		wantOpens = 1
	}
	if err == nil || stream != nil || pods.opens != wantOpens {
		t.Fatal("unbound unrecorded source was accepted", err, pods.opens)
	}
}

func (p *unrecordedLogPods) configure(field string, w *wf.Workflow, entry *runlog.ContainerLog) {
	switch field {
	case "live-workflow":
		w.Status.Phase = wf.WorkflowRunning
	case "uid":
		p.pod.UID = "replacement"
	case "owner":
		p.pod.OwnerReferences[0].UID = "foreign"
	case "namespace":
		p.pod.Namespace = "foreign"
	case "container":
		entry.Container = "undeclared"
	case "node-name":
		delete(p.pod.Annotations, "workflows.argoproj.io/node-name")
	case "replacement-after-open":
		p.afterOpen = func() { p.pod.UID = "replacement" }
	}
}
