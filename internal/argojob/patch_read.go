package argojob

import (
	"context"
	"slices"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type patchRead struct {
	binding    nativebinding.RunBinding
	query      assistpatch.ReadRequest
	run        stateport.Run
	sourceFree bool
}

func (e *Executor) RunPatch(ctx context.Context, b nativebinding.RunBinding, q assistpatch.ReadRequest) (assistpatch.PageResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var out assistpatch.PageResult
	err := e.patches.With(ctx, b.RunID, func(s *assistpatch.State, present bool) error {
		// Read the chain head under the same gate as release and collection.
		r, err := e.config.Runs.Run(ctx, b.RunID)
		if err != nil {
			return err
		}
		sourceFree, err := patchReadBinding(r, b)
		if err != nil {
			return err
		}
		read := patchRead{binding: b, query: q, run: r, sourceFree: sourceFree}
		if err := e.checkRetainedPatch(ctx, read); err != nil {
			return err
		}
		candidate, err := e.patchCandidate(ctx, read, s, present)
		if err != nil {
			return err
		}
		if len(candidate.ExportParts) > 0 {
			candidate, err = e.exportPatchPart(ctx, r, candidate, q.Step)
			if err != nil {
				return err
			}
		} else if candidate.CheckedDigest != candidate.Metadata.Digest {
			if err := e.checkPatchSecrets(ctx, r, &candidate); err != nil {
				return err
			}
		}
		out, err = assistpatch.Page(candidate, q, nil)
		return err
	})
	if err != nil {
		return assistpatch.PageResult{}, err
	}
	return out, nil
}

func patchReadBinding(r stateport.Run, b nativebinding.RunBinding) (sourceFree bool, err error) {
	if r.ID != b.RunID || !r.Origin.AssistRequested || b.Workflow.UID == "" || r.Origin.NativeUID() != b.Workflow.UID || r.Origin.WorkflowName != b.Workflow.Name || r.Admission.Identity.Namespace != b.Workflow.Namespace {
		return false, assistpatch.Unavailable()
	}
	if main, ok := mainBinding(r); ok {
		if main.Revision != b.Revision {
			return false, assistpatch.Unavailable()
		}
		return false, nil
	}
	err = checkSourceFreeRead(r, b)
	return err == nil, err
}

func checkSourceFreeRead(r stateport.Run, b nativebinding.RunBinding) error {
	if r.Status != stepmodel.RunRunning || r.Assistance.Patch.State != "" || r.Admission.SourceReceipt.Revision != b.Revision || r.Admission.Workflow == nil {
		return assistpatch.Unavailable()
	}
	// A missing binding yields an empty patch only if the sealed workflow
	// never declared a workspace to capture.
	return eachTemplate(r.Admission.Workflow, checkNoPatchSource)
}

func checkNoPatchSource(t *wf.Template, _ string) error {
	if slices.ContainsFunc(t.Inputs.Artifacts, func(a wf.Artifact) bool { return a.Path == "/work/src" }) {
		return assistpatch.Unavailable()
	}
	return nil
}

func (e *Executor) patchCandidate(ctx context.Context, p patchRead, s *assistpatch.State, present bool) (assistpatch.State, error) {
	if p.run.Status != stepmodel.RunRunning {
		// Retention grants availability, never a new role or a helper promise.
		if e.config.PatchStore != nil && terminalChild(p.run) {
			if err := e.restorePatch(ctx, p.binding, p.run, s); err != nil {
				return assistpatch.State{}, err
			}
			present = s.Metadata.State == "sealed"
		}
		if !retainedPatch(p, *s, present) {
			return assistpatch.State{}, assistpatch.Unavailable()
		}
		return *s, nil
	}
	committed, err := e.committedPatch(ctx, p, s)
	if err != nil {
		return assistpatch.State{}, err
	}
	if committed {
		return *s, nil
	}
	h, err := e.selectedPatchHold(ctx, p)
	if err != nil {
		return assistpatch.State{}, err
	}
	if p.sourceFree {
		if s.Metadata.State != "" {
			return assistpatch.State{}, assistpatch.Unavailable()
		}
		if _, err := e.PickupHold(ctx, p.binding, h, nil); err != nil {
			return assistpatch.State{}, err
		}
		return s.Fold(0, assistpatch.Capture{}, nil, nil)
	}
	return e.previewHeldPatch(ctx, p, h, s)
}

// committedPatch restores the recorded delta of a pushed fix. It reports false
// when the held Pod can hold more than that delta.
func (e *Executor) committedPatch(ctx context.Context, p patchRead, s *assistpatch.State) (bool, error) {
	if p.run.Assistance.Patch.State != "sealed" {
		return false, nil
	}
	head, err := e.config.Runs.AssistPatchHead(ctx, p.run.ID)
	if err != nil || head.FixSHA == "" || p.editedBeside(head) {
		return false, err
	}
	err = e.restorePatch(ctx, p.binding, p.run, s)
	return err == nil, err
}

// A live edit needs an open cycle. One later than the commit's own, or one of the
// requested step, can hold changes that the recorded commit patch does not show.
func (p patchRead) editedBeside(head model.AssistCycle) bool {
	return slices.ContainsFunc(p.run.Assistance.Cycles, func(c model.AssistCycle) bool {
		return c.Outcome == "open" && (c.Sequence > head.Sequence ||
			c.Sequence < head.Sequence && p.run.StepNames().StepSelector(c.Step) == p.query.Step)
	})
}

func (e *Executor) previewHeldPatch(ctx context.Context, p patchRead, h model.LiveHold, s *assistpatch.State) (assistpatch.State, error) {
	if err := e.restorePatch(ctx, p.binding, p.run, s); err != nil {
		return assistpatch.State{}, err
	}
	capture, err := e.readHoldPreview(ctx, h)
	if err != nil {
		return assistpatch.State{}, err
	}
	cycle, err := e.config.Runs.OpenAssistCycle(ctx, p.run.ID, h.NodeID)
	if err != nil {
		return assistpatch.State{}, err
	}
	seq := s.Metadata.Version
	if cycle.Sequence > 0 {
		seq = cycle.Sequence
	}
	next, err := e.composeHeldPatch(ctx, p.run, *s, heldCapture{sequence: seq, capture: capture})
	if err == nil {
		e.recordPatchExport(ctx, &next, patchExportCapture{run: p.run, request: HoldResumeRequest{Binding: p.binding, Hold: h}, before: *s, capture: capture})
	}
	return next, err
}

func (e *Executor) readHoldPreview(ctx context.Context, h model.LiveHold) (assistpatch.Capture, error) {
	var capture assistpatch.Capture
	err := e.patchRPC(ctx, h, "preview", &capture)
	if holdRefusal(err) && publicerr.Classify(err).Reason() != assistpatch.UnavailableReason {
		err = &stateport.HoldRefusalError{Hold: h, Err: err}
	}
	return capture, err
}

func (e *Executor) selectedPatchHold(ctx context.Context, p patchRead) (model.LiveHold, error) {
	rows, err := e.observedHolds(ctx, p.binding)
	if err != nil {
		return model.LiveHold{}, err
	}
	if p.sourceFree && len(rows) == 0 {
		problem := publicerr.New(publicerr.InvalidTransition, "No hold is confirmed for this workflow.", "Wait for a hold or the final result.", nil)
		problem.ID = "assist_patch"
		problem.Context = []string{"next: oberth run wait " + publicerr.ShellWord(p.run.ID) + " --until held"}
		return model.LiveHold{}, problem
	}
	selected := patchHoldRows(rows, p.query.Step, p.run)
	if p.query.Step == "" && len(rows) == 0 {
		problem := publicerr.New(publicerr.InvalidTransition, "Patch is readable after the run ends.", "Read the patch after the run ends: oberth run patch <run>.", nil)
		problem.ID = "assist_patch"
		return model.LiveHold{}, problem
	}
	if p.query.Step != "" && len(selected) == 0 {
		steps, err := e.config.Runs.Steps(ctx, p.run.ID)
		if err != nil {
			return model.LiveHold{}, err
		}
		if problem := stateport.UnconfirmedHold(p.run, p.query.Step, steps); problem != nil {
			problem.ID = "assist_patch"
			return model.LiveHold{}, problem
		}
		problem := publicerr.New(publicerr.InvalidTransition, "Selected step is not held.", e.missingPatchHoldRemedy(ctx, p, rows), nil)
		problem.ID = "assist_patch"
		return model.LiveHold{}, problem
	}
	if len(selected) != 1 {
		return model.LiveHold{}, patchHoldListRefusal(p.run.ID, "select one held step", "List held steps and use --step to read one contribution.")
	}
	return e.checkedPatchHold(ctx, p, selected[0])
}

func patchHoldListRefusal(runID, reason, remedy string) error {
	problem := publicerr.New(publicerr.InvalidTransition, reason, remedy, nil)
	problem.ID = "assist_patch"
	problem.Context = []string{"next: oberth run hold list " + publicerr.ShellWord(runID)}
	return problem
}

func (e *Executor) checkedPatchHold(ctx context.Context, p patchRead, h model.LiveHold) (model.LiveHold, error) {
	h.AvailabilityUnknown = false
	if err := e.currentHold(ctx, p.binding, &h); err != nil {
		return model.LiveHold{}, err
	}
	_, err := e.checkHoldEligibility(ctx, holdEligibilityRequest{binding: p.binding, hold: &h, observed: true, secretPush: offerSecretStep})
	if holdReadiness(err) != nil {
		return model.LiveHold{}, err
	}
	w, err := e.unpackedHold(ctx, p.binding)
	if err != nil {
		return model.LiveHold{}, err
	}
	if !p.sourceFree && !heldHasMain(p.run, w, h) {
		return model.LiveHold{}, assistpatch.Unavailable()
	}
	return h, nil
}

func (e *Executor) missingPatchHoldRemedy(ctx context.Context, p patchRead, rows []model.LiveHold) string {
	switch len(rows) {
	case 0:
		return "No step is held now; read the patch after the run ends: oberth run patch <run>."
	case 1:
		if _, err := e.checkedPatchHold(ctx, p, rows[0]); err == nil {
			return "Read the combined patch: oberth run patch <run>."
		}
	}
	return "List held steps: oberth run hold list <run>."
}

func patchHoldRows(rows []model.LiveHold, step string, r stateport.Run) []model.LiveHold {
	var selected []model.LiveHold
	for _, h := range rows {
		if step == "" && h.AvailabilityUnknown {
			continue
		}
		if step == "" || r.StepNames().StepSelector(h.Step) == step {
			selected = append(selected, h)
		}
	}
	// A cold observer may still have one unambiguous native candidate. Verify
	// that selected Pod directly without probing the rest of the workflow.
	if step == "" && len(selected) == 0 && len(rows) == 1 {
		selected = rows
	}
	return selected
}

func (e *Executor) patchSecrets(ctx context.Context, r stateport.Run) ([][]byte, error) {
	if e.config.PatchSecrets != nil {
		return e.config.PatchSecrets(ctx, r)
	}
	// The server's write-only store role cannot resolve secret-route material.
	// Missing resolution refuses; it grants neither the server nor helper a new role.
	for _, entry := range r.Admission.Plan.Entries {
		if entry.SecretRoute {
			return nil, assistpatch.Unavailable()
		}
	}
	for _, grant := range r.Admission.Grants {
		if grant.Kind == "secret" {
			return nil, assistpatch.Unavailable()
		}
	}
	return nil, nil
}

func retainedPatch(p patchRead, s assistpatch.State, present bool) bool {
	return terminalChild(p.run) && (p.query.Step == "" || len(s.ExportParts) > 0 || retainedPatchStep(p)) && present && s.Metadata.State == "sealed" && p.run.Assistance.Patch.State == "sealed" && s.Metadata.Digest == p.run.Assistance.Patch.Digest && s.Metadata.Version == p.run.Assistance.Patch.Version
}

func (e *Executor) checkRetainedPatch(ctx context.Context, p patchRead) error {
	if p.run.Status == stepmodel.RunRunning || p.run.Assistance.Patch.State != "sealed" {
		return nil
	}
	if !p.run.RetainsAssistPatch(e.config.Now()) {
		if !terminalChild(p.run) || p.run.FinishedAt == nil {
			return assistpatch.Unavailable()
		}
		return assistpatch.Refuse(stateport.AssistPatchExpired)
	}
	if err := e.checkRetainedCheckpoint(p.run.ID); err != nil {
		return err
	}
	if e.config.Workflows != nil {
		w, err := e.config.Workflows.Get(ctx, p.binding.Workflow.Name, meta.GetOptions{})
		if !apierrors.IsNotFound(err) && (err != nil || e.verifyObserved(ctx, p.binding, w) != nil) {
			return assistpatch.Unavailable()
		}
	}
	return nil
}

// A terminal step locator selects the final combined patch of this run. It must
// name a contributor; it never reopens a retired Pod or exports a stale sibling.
func retainedPatchStep(p patchRead) bool {
	if p.query.Step == "" {
		return true
	}
	for _, c := range p.run.Assistance.Cycles {
		if p.run.StepNames().StepSelector(c.Step) == p.query.Step && c.Patch.State == "sealed" {
			return true
		}
	}
	return false
}

func (e *Executor) checkPatchSecrets(ctx context.Context, r stateport.Run, s *assistpatch.State) error {
	values, err := e.patchSecrets(ctx, r)
	defer func() {
		for _, v := range values {
			clear(v)
		}
	}()
	if err != nil {
		return assistpatch.Refuse("patch secret check unavailable")
	}
	if _, err = assistpatch.Page(*s, assistpatch.ReadRequest{Limit: 1}, values); err != nil {
		return err
	}
	s.CheckedDigest = s.Metadata.Digest
	return nil
}

func (e *Executor) checkRetainedCheckpoint(id string) error {
	if e.config.PatchStore == nil {
		return nil
	}
	exists, err := e.config.PatchStore.Exists(id)
	if err != nil {
		return err
	}
	if !exists {
		return assistpatch.Refuse(stateport.AssistPatchUnavailable)
	}
	return nil
}
