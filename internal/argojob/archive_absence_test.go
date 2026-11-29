package argojob

import (
	"context"
	"errors"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

type absentArchiveWorkflow struct{ Workflows }

func (absentArchiveWorkflow) Get(context.Context, string, meta.GetOptions) (*wf.Workflow, error) {
	return nil, apierrors.NewNotFound(schema.GroupResource{Resource: "workflows"}, "run")
}

func TestArchiveAbsenceWithoutHandoffRemainsUnknown(t *testing.T) {
	e, tr, _, _ := reviewR2Executor(t, &reviewR2Reporter{})
	e.config.Workflows = absentArchiveWorkflow{}
	tr.archiveOnly, tr.completed = true, true
	err := e.observeArchive(t.Context(), tr)
	if !errors.Is(err, errArchivePending) || tr.settled {
		t.Fatal("native absence proved archive completion", err, tr.settled)
	}
}

type nativeArchiveProbe struct{ committed bool }

func (*nativeArchiveProbe) ArchiveReady(context.Context, string, string) (bool, error) {
	return false, nil
}
func (p *nativeArchiveProbe) CompleteArchive(context.Context, string, string, bool) error {
	p.committed = true
	return nil
}

func TestArchiveRunningWorkflowCannotHandOff(t *testing.T) {
	e, tr, native, _ := reviewR2Executor(t, &reviewR2Reporter{})
	native.w.Status.Phase, native.w.Status.Nodes = wf.WorkflowRunning, wf.Nodes{}
	probe := &nativeArchiveProbe{}
	e.config.Archives = probe
	tr.archiveOnly, tr.completed = true, true
	err := e.observeArchive(t.Context(), tr)
	if !errors.Is(err, errArchivePending) || tr.settled || probe.committed {
		t.Fatal("running native work became a durable archive generation", err, tr.settled, probe.committed)
	}
}
