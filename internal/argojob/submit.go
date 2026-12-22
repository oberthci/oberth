package argojob

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/argoproj/argo-workflows/v4/util/instanceid"
	"github.com/argoproj/argo-workflows/v4/workflow/packer"
	core "k8s.io/api/core/v1"
	"strconv"
	"strings"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/util/retry"
)

// Create posts once, binds in the durable store and starts observation.
func (e *Executor) Create(ctx context.Context, p *admissioncontract.PreparedAdmission) (nativebinding.RunBinding, error) {
	v := p.View()
	r, err := e.config.Runs.Run(ctx, v.RunID)
	if err != nil {
		return nativebinding.RunBinding{}, err
	}
	name := nativebinding.WorkflowName(v.RunID)
	w := v.Workflow.DeepCopy()
	w.Name, w.GenerateName = name, ""
	obligations, err := e.config.Runs.Obligations(ctx, v.RunID)
	if err != nil {
		return nativebinding.RunBinding{}, err
	}
	for _, obligation := range obligations {
		if obligation.Kind == "stop" {
			w.Spec.Shutdown = wf.ShutdownStrategyTerminate
		}
	}
	stampSubmission(w, v, r.RepositoryID)
	w.Finalizers = append(w.Finalizers, nativebinding.RecordFinalizer)
	instanceid.NewService(e.config.InstanceID).Label(w)
	fresh, err := e.config.Runs.ClaimWorkflowCreate(ctx, v.RunID)
	if err != nil {
		return nativebinding.RunBinding{}, unavailable(err)
	}
	if !fresh {
		return e.findClaimedCreate(ctx, v.RunID)
	}
	created, err := e.createWorkflow(ctx, v.RunID, w)
	if err != nil {
		return nativebinding.RunBinding{}, err
	}
	b := runBinding(v, r.RepositoryID, nativebinding.Object{Namespace: w.Namespace, Name: name, UID: string(created.UID)})
	if err = verifyWorkflow(b, created); err != nil {
		return nativebinding.RunBinding{}, err
	}
	if err = e.config.Runs.BindWorkflow(ctx, stateport.Action{Actor: r.Origin.Actor}, b); err != nil {
		return b, err
	}
	e.track(b, v.Plan, trackingSeed{})
	return b, nil
}

// A reservation never authorizes another POST, even when its object is absent.
func (e *Executor) findClaimedCreate(ctx context.Context, id string) (nativebinding.RunBinding, error) {
	r, err := e.config.Runs.Run(ctx, id)
	if err != nil {
		return nativebinding.RunBinding{}, unavailable(err)
	}
	b, found, err := e.Find(ctx, r)
	if err == nil && !found && r.Origin.NativeUID() == "" {
		err = savedCreateResult(r.Origin.WorkflowCreateResult)
	}
	return b, err
}

func (e *Executor) createWorkflow(ctx context.Context, id string, w *wf.Workflow) (*wf.Workflow, error) {
	created, err := e.config.Workflows.Create(ctx, w, meta.CreateOptions{})
	if err == nil {
		return created, nil
	}
	answer := createRefusal(err)
	result := model.WorkflowCreateResult{Detail: err.Error()}
	if answer != nil {
		result.Refused, result.Forbidden, result.Reason = true, answer.Code() == publicerr.Forbidden, answer.Reason()
	} else {
		answer = createUnknown(err)
	}
	if saveErr := e.config.Runs.RecordWorkflowCreateResult(ctx, id, result); saveErr != nil {
		return nil, errors.Join(answer, unavailable(saveErr))
	}
	if result.Refused {
		return nil, answer
	}
	created, readErr := e.config.Workflows.Get(ctx, w.Name, meta.GetOptions{})
	if readErr == nil {
		return created, nil
	}
	if apierrors.IsNotFound(readErr) {
		answer = createUnknown(errors.Join(err, readErr))
		answer.Detail = err.Error()
		return nil, answer
	}
	return nil, errors.Join(answer, unavailable(readErr))
}

// Find reads the native object without another POST. Absence is an observation;
// startup can settle a prior reservation, while Create keeps its outcome unknown.
func (e *Executor) Find(ctx context.Context, r stateport.Run) (nativebinding.RunBinding, bool, error) {
	unbound := r.Origin.NativeUID() == ""
	if unbound && r.Origin.WorkflowCreateResult.Refused {
		return nativebinding.RunBinding{}, false, savedCreateResult(r.Origin.WorkflowCreateResult)
	}
	name := nativebinding.WorkflowName(r.ID)
	w, err := e.config.Workflows.Get(ctx, name, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nativebinding.RunBinding{}, false, nil
	}
	if err != nil {
		if unbound && r.Origin.WorkflowName != "" {
			return nativebinding.RunBinding{}, false, errors.Join(savedCreateResult(r.Origin.WorkflowCreateResult), unavailable(err))
		}
		return nativebinding.RunBinding{}, false, unavailable(err)
	}
	b := runBinding(r.Admission, r.RepositoryID, nativebinding.Object{Namespace: r.Admission.Identity.Namespace, Name: name, UID: string(w.UID)})
	if err = verifyWorkflow(b, w); err != nil {
		return nativebinding.RunBinding{}, false, err
	}
	if err = e.config.Runs.BindWorkflow(ctx, stateport.Action{Actor: r.Origin.Actor}, b); err != nil {
		return b, false, err
	}
	e.track(b, r.Admission.Plan, trackingSeed{})
	return b, true, nil
}
func runBinding(v admissioncontract.PreparedView, repo int64, o nativebinding.Object) nativebinding.RunBinding {
	return nativebinding.RunBinding{Workflow: o, RepositoryID: repo, RunID: v.RunID, Revision: sourcecontract.Revision{Repository: v.Repository, Commit: v.CommitSHA}, Ref: v.Ref, Trigger: string(v.Trigger), Identity: v.Digest, SpecSHA256: v.SpecDigest}
}
func uncertain(err error) bool {
	return !apierrors.IsInvalid(err) && !apierrors.IsBadRequest(err) && !authorizationRefusal(err) && !apierrors.IsNotFound(err) && !apierrors.IsMethodNotSupported(err) && !apierrors.IsRequestEntityTooLargeError(err) && !apierrors.IsNotAcceptable(err) && !apierrors.IsUnsupportedMediaType(err)
}

func authorizationRefusal(err error) bool {
	if apierrors.IsUnauthorized(err) {
		return true
	}
	if !apierrors.IsForbidden(err) || apierrors.HasStatusCause(err, core.NamespaceTerminatingCause) {
		return false
	}
	if apierrors.HasStatusCause(err, meta.CauseTypeForbidden) {
		return true
	}
	var status apierrors.APIStatus
	if !errors.As(err, &status) {
		return false
	}
	message := status.Status().Message
	return strings.Contains(message, "cannot create resource") || strings.Contains(message, "ValidatingAdmissionPolicy ") || strings.HasPrefix(message, "admission webhook ") && strings.Contains(message, " denied the request")
}

// Adopt uses matching cached ownership; only live reads establish a mismatch
// or absence, since an informer may still name the predecessor after a resume.
func (e *Executor) Adopt(ctx context.Context, b nativebinding.RunBinding) (*wf.Workflow, error) {
	if err := b.Validate(); err != nil {
		return nil, err
	}
	if e.config.Cache != nil {
		if w, ok := e.config.Cache.Workflow(b.Workflow.Name); ok && e.verifyObserved(ctx, b, w) == nil && w.Labels[nativebinding.RunLabel] != "" {
			return w, nil
		}
	}
	w, err := e.config.Workflows.Get(ctx, b.Workflow.Name, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, absent(err)
	}
	if err != nil {
		return nil, unavailable(err)
	}
	if err := e.verifyObserved(ctx, b, w); err != nil {
		return w, err
	}
	return e.completeChildRunLabel(ctx, w)
}
func verifyWorkflow(b nativebinding.RunBinding, w *wf.Workflow) error {
	if w == nil {
		return ownership(nil)
	}
	got := b
	got.Workflow = nativebinding.Object{Namespace: w.Namespace, Name: w.Name, UID: string(w.UID)}
	got.RunID, got.Ref, got.SpecSHA256 = w.Annotations[nativebinding.RunIDAnnotation], w.Annotations[nativebinding.RefAnnotation], w.Annotations[nativebinding.IdentityAnnotation]
	got.RepositoryID, _ = strconv.ParseInt(w.Labels[nativebinding.RepositoryLabel], 10, 64)
	got.Revision.Commit, got.Trigger = w.Labels[nativebinding.CommitLabel], w.Labels[nativebinding.TriggerLabel]
	if w.Labels[nativebinding.EngineLabel] != nativebinding.EngineValue || w.Labels[nativebinding.RunLabel] != b.RunID {
		return ownership(nil)
	}
	if err := b.Verify(got); err != nil {
		return ownership(err)
	}
	return nil
}
func (e *Executor) Stop(ctx context.Context, b nativebinding.RunBinding) error {
	return e.requestStop(ctx, b, wf.ShutdownStrategyStop)
}
func (e *Executor) Terminate(ctx context.Context, b nativebinding.RunBinding) error {
	return e.requestStop(ctx, b, wf.ShutdownStrategyTerminate)
}
func (e *Executor) requestStop(ctx context.Context, b nativebinding.RunBinding, mode wf.ShutdownStrategy) error {
	err := e.cancel(ctx, b, mode)
	if err != nil {
		e.failedStop(b.Workflow.Name, err)
	}
	return err
}
func (e *Executor) cancel(ctx context.Context, b nativebinding.RunBinding, mode wf.ShutdownStrategy) error {
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return e.cancelWorkflow(ctx, b, mode)
	})
	if apierrors.IsConflict(err) {
		return unavailable(err)
	}
	return err
}

func (e *Executor) cancelWorkflow(ctx context.Context, b nativebinding.RunBinding, mode wf.ShutdownStrategy) error {
	w, err := e.config.Workflows.Get(ctx, b.Workflow.Name, meta.GetOptions{})
	if err != nil {
		return unavailable(err)
	}
	if err = e.verifyObserved(ctx, b, w); err != nil {
		return err
	}
	if terminalWorkflow(w) {
		return nil
	}
	mode, err = cancellationMode(ctx, w, mode)
	if err != nil {
		return err
	}
	if w.Spec.Shutdown == wf.ShutdownStrategyTerminate || w.Spec.Shutdown == mode {
		return nil
	}
	// Storage checks the expected version as a conflict; a JSON test yields 422.
	body, _ := json.Marshal([]map[string]any{{"op": "test", "path": "/metadata/uid", "value": b.Workflow.UID}, {"op": "replace", "path": "/metadata/resourceVersion", "value": w.ResourceVersion}, {"op": "add", "path": "/spec/shutdown", "value": mode}})
	_, err = e.config.Workflows.Patch(ctx, PatchRequest{Name: w.Name, Body: body})
	return err
}

// unpacked owns one copy; the native synchronous decompressor is checked for
// cancellation on both sides, rather than advertised as interruptible I/O.
func (e *Executor) unpacked(ctx context.Context, b nativebinding.RunBinding) (*wf.Workflow, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	w, err := e.Adopt(ctx, b)
	if err != nil {
		return nil, err
	}
	w = w.DeepCopy()
	if err = packer.DecompressWorkflow(ctx, w); err != nil {
		return nil, err
	}
	return w, ctx.Err()
}
