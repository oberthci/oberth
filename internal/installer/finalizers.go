package installer

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	argoclient "github.com/argoproj/argo-workflows/v4/pkg/client/clientset/versioned"
	argotyped "github.com/argoproj/argo-workflows/v4/pkg/client/clientset/versioned/typed/workflow/v1alpha1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// FinalizerScope binds destructive installation removal to its pipeline
// namespace and controller instance. Other installations and finalizers stay.
type FinalizerScope struct{ Namespace, Instance string }

const archiveFinalizer = "oberth.ci/run-record"

func (e *Engine) releaseRunFinalizers(ctx context.Context, scope FinalizerScope) error {
	if e.Finalizers != nil {
		return e.Finalizers(ctx, scope)
	}
	if e.Cluster.Config == nil {
		return problem("wiring", nil)
	}
	client, err := argoclient.NewForConfig(e.Cluster.Config)
	if err != nil {
		return (&finalizerProgress{}).failure("create finalizer client", scope.Namespace+"/*", err)
	}
	return ReleaseRunFinalizers(ctx, client, scope)
}

// ReleaseRunFinalizers is used before rollback and by the pre-delete Helm hook.
// It grants no Workflow deletion authority and never removes another finalizer.
func ReleaseRunFinalizers(ctx context.Context, client argoclient.Interface, scope FinalizerScope) error {
	progress := &finalizerProgress{}
	if scope.Namespace == "" || scope.Instance == "" {
		return progress.failure("validate finalizer scope", scope.Namespace+"/*", fmt.Errorf("installation finalizer scope is missing"))
	}
	if err := releaseCronFinalizers(ctx, client, scope, progress); err != nil {
		return err
	}
	workflows := client.ArgoprojV1alpha1().Workflows(scope.Namespace)
	options := meta.ListOptions{LabelSelector: "oberth.ci/engine=argo,workflows.argoproj.io/controller-instanceid=" + scope.Instance, Limit: 200}
	for {
		page, err := workflows.List(ctx, options)
		if err != nil {
			return progress.failure("list Workflow finalizers", "Workflow "+scope.Namespace+"/*", err)
		}
		for _, w := range page.Items {
			if !scope.workflow(&w) || !slices.Contains(w.Finalizers, archiveFinalizer) {
				continue
			}
			err = updateListedObject(ctx, &w, listedUpdate[*wf.Workflow]{
				read: func(ctx context.Context) (*wf.Workflow, error) {
					return workflows.Get(ctx, w.Name, meta.GetOptions{})
				},
				owned: scope.workflow,
				write: func(ctx context.Context, current *wf.Workflow) error {
					return progress.workflow(ctx, workflows, current)
				},
			})
			if err != nil {
				return progress.failure("release Workflow finalizer", "Workflow "+scope.Namespace+"/"+w.Name, err)
			}
		}
		if page.Continue == "" {
			return nil
		}
		options.Continue = page.Continue
	}
}

func (scope FinalizerScope) matches(namespace string, labels map[string]string) bool {
	return namespace == scope.Namespace && labels["workflows.argoproj.io/controller-instanceid"] == scope.Instance
}
func (scope FinalizerScope) workflow(w *wf.Workflow) bool {
	return scope.matches(w.Namespace, w.Labels) && w.Labels["oberth.ci/engine"] == "argo"
}
func (scope FinalizerScope) cron(w *wf.CronWorkflow) bool {
	return scope.matches(w.Namespace, w.Labels) && w.Labels["app.kubernetes.io/managed-by"] == "oberth"
}

func (p *finalizerProgress) workflow(ctx context.Context, client argotyped.WorkflowInterface, w *wf.Workflow) error {
	if !slices.Contains(w.Finalizers, archiveFinalizer) {
		return nil
	}
	finalizers := slices.DeleteFunc(slices.Clone(w.Finalizers), func(f string) bool { return f == archiveFinalizer })
	patch, _ := json.Marshal([]map[string]any{
		{"op": "test", "path": "/metadata/uid", "value": w.UID},
		{"op": "test", "path": "/metadata/resourceVersion", "value": w.ResourceVersion},
		{"op": "replace", "path": "/metadata/finalizers", "value": finalizers},
	})
	_, err := client.Patch(ctx, w.Name, types.JSONPatchType, patch, meta.PatchOptions{})
	p.record(err)
	return err
}

// Clear inheritance before touching children, including on an interrupted retry.
func releaseCronFinalizers(ctx context.Context, client argoclient.Interface, scope FinalizerScope, progress *finalizerProgress) error {
	parents := client.ArgoprojV1alpha1().CronWorkflows(scope.Namespace)
	options := meta.ListOptions{LabelSelector: "app.kubernetes.io/managed-by=oberth,workflows.argoproj.io/controller-instanceid=" + scope.Instance, Limit: 200}
	for {
		page, err := parents.List(ctx, options)
		if err != nil {
			return progress.failure("list CronWorkflow finalizers", "CronWorkflow "+scope.Namespace+"/*", err)
		}
		for _, parent := range page.Items {
			if !scope.cron(&parent) || parent.Spec.WorkflowMetadata == nil || !slices.Contains(parent.Spec.WorkflowMetadata.Finalizers, archiveFinalizer) {
				continue
			}
			err = updateListedObject(ctx, &parent, listedUpdate[*wf.CronWorkflow]{
				read: func(ctx context.Context) (*wf.CronWorkflow, error) {
					return parents.Get(ctx, parent.Name, meta.GetOptions{})
				},
				owned: scope.cron,
				write: func(ctx context.Context, current *wf.CronWorkflow) error {
					return progress.cron(ctx, parents, current)
				},
			})
			if err != nil {
				return progress.failure("release CronWorkflow finalizer", "CronWorkflow "+scope.Namespace+"/"+parent.Name, err)
			}
		}
		if page.Continue == "" {
			return nil
		}
		options.Continue = page.Continue
	}
}
func (p *finalizerProgress) cron(ctx context.Context, client argotyped.CronWorkflowInterface, parent *wf.CronWorkflow) error {
	if parent.Spec.WorkflowMetadata == nil || !slices.Contains(parent.Spec.WorkflowMetadata.Finalizers, archiveFinalizer) {
		return nil
	}
	parent = parent.DeepCopy()
	parent.Spec.WorkflowMetadata.Finalizers = slices.DeleteFunc(parent.Spec.WorkflowMetadata.Finalizers, func(f string) bool { return f == archiveFinalizer })
	_, err := client.Update(ctx, parent, meta.UpdateOptions{})
	p.record(err)
	return err
}
