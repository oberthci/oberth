package argojob

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/pkg/argoworkflow"
)

func mainBinding(r stateport.Run) (sourcecontract.Binding, bool) {
	for _, b := range r.Admission.SourceBindings {
		if b.Descriptor.Kind == sourcecontract.Main {
			return b, true
		}
	}
	return sourcecontract.Binding{}, false
}
func (e *Executor) patchRPC(ctx context.Context, h model.LiveHold, op string, value any) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	call := holdPatchCall{op: op, id: "patch-" + op, value: value}
	err, complete := e.patchCall(ctx, h, call)
	if op == "capture" && !complete {
		retry, cancelRetry := context.WithTimeout(ctx, holdRecoveryGrace)
		defer cancelRetry()
		// The process sweep deliberately kills the requesting main-container
		// exec. Read the stored result without replaying the capture.
		for {
			if !waitHoldRecovery(retry, 50*time.Millisecond) {
				return assistpatch.Unavailable()
			}
			call.op = "capture-result"
			err, complete = e.patchCall(ctx, h, call)
			if complete {
				break
			}
		}
	}
	return err
}

type holdPatchCall struct {
	op, id string
	value  any
}

func (e *Executor) patchCall(ctx context.Context, h model.LiveHold, call holdPatchCall) (error, bool) {
	out, diagnostic := &boundedOutput{limit: assistpatch.MaxWire}, &boundedOutput{limit: assistpatch.MaxManifest}
	command, err := e.patchOperation(ctx, h, call.op, call.id)
	if err != nil {
		return err, true
	}
	err = e.execHold(ctx, ExecRequest{Pod: h.PodName, Container: "main", Command: command, Out: out, Err: diagnostic})
	if holdRefusal(err) {
		return err, true
	}
	f, _, ok := holdReply(diagnostic.body.Bytes())
	matched := ok && f.Generation == h.Generation && f.OperationID == call.id
	if err != nil || !matched || f.Type != "exit" || f.Code != 0 || out.truncated {
		return patchRPCFailure(f, matched), matched
	}
	if call.value != nil && json.Unmarshal(out.body.Bytes(), call.value) != nil {
		return assistpatch.Unavailable(), true
	}
	return nil, true
}
func patchRPCFailure(f holdFrame, ok bool) error {
	if ok && f.Type == "refused" {
		if refusal := model.HoldGitInspectionError(f.Refusal); refusal != nil {
			return refusal
		}
		switch f.Reason {
		case assistpatch.GitMetadataReason, "git metadata unsupported":
			// Changed Git metadata stays changed: the answer is a pushed fix, not a retry.
			return &holdRecoveryError{resumeRefusal(f.Reason, f.Reason), holdRetry}
		case assistpatch.CaptureReason:
			return assistpatch.CaptureUnavailable()
		case "hold processes remain", "hold scan unavailable; retry resume":
			return holdProcessReply(f)
		case assistpatch.FileBoundsReason, assistpatch.TotalBoundsReason, assistpatch.CountBoundsReason, "patch exceeds byte bound":
			e := publicerr.Classify(assistpatch.Refuse(f.Reason))
			e.Detail = f.Detail
			return e
		case "patch apply incomplete", "pending source changed", "patch path outside source", "patch write refused", "patch does not match source", "source already captured", "hold has no delivered source", "invalid source patch", "patch includes .oberth files", "patch file type unsupported", "assist inventory too large", "patch outputs unresolved":
			return assistpatch.Refuse(f.Reason)
		}
	}
	return assistpatch.Unavailable()
}
func (e *Executor) patchBase(ctx context.Context, b sourcecontract.Binding, paths map[string]bool) (assistpatch.Base, error) {
	if e.config.AssistSource == nil {
		return assistpatch.Base{}, assistpatch.Unavailable()
	}
	body, tree, err := e.config.AssistSource(ctx, b)
	if err != nil {
		return assistpatch.Base{}, assistpatch.Unavailable(err)
	}
	defer body.Close()
	return assistpatch.ReadBase(ctx, body, paths, tree)
}
func (e *Executor) restorePatch(ctx context.Context, b nativebinding.RunBinding, r stateport.Run, s *assistpatch.State) error {
	p := r.Assistance.Patch
	if p.State == "blocked" && p.Version == 0 {
		return assistpatch.Unavailable()
	}
	if p.State != "sealed" {
		return nil
	}
	if s.Metadata.State == "sealed" && s.Metadata.Digest == p.Digest && s.Metadata.Version == p.Version {
		return nil
	}
	rec, err := e.patchRecovery(ctx, b, r)
	if err != nil {
		return err
	}
	rebuilt, err := e.rebuildPatch(ctx, r, rec)
	if err == nil {
		*s = rebuilt
	}
	return err
}
func (e *Executor) checkpointPatchPod(ctx context.Context, b nativebinding.RunBinding, r stateport.Run) (assistpatch.Recovery, error) {
	head, err := e.config.Runs.AssistPatchHead(ctx, r.ID)
	if err != nil {
		return assistpatch.Recovery{}, assistpatch.Unavailable()
	}
	w, err := e.unpackedHold(ctx, b)
	if err != nil {
		return assistpatch.Recovery{}, assistpatch.Unavailable()
	}
	// Legacy recovery needs only the Pod that wrote the durable checkpoint.
	for _, h := range holdCandidates(w, e.config.Cache.Pods(w.Name), b.RunID) {
		if h.PodUID != head.PodUID {
			continue
		}
		probe, cancel := context.WithTimeout(ctx, min(holdDiscoveryTimeout, e.config.ObservationTimeout))
		err := e.currentHold(probe, b, &h)
		cancel()
		if err != nil {
			return assistpatch.Recovery{}, assistpatch.Unavailable()
		}
		rec, err := e.readPatchPod(ctx, b, h)
		if err != nil && model.HoldGitInspectionError(publicerr.Classify(err).ID) != nil {
			return rec, err
		}
		if err != nil || !matchesPatchPod(rec.Manifest, r, b, h) {
			return assistpatch.Recovery{}, assistpatch.Unavailable()
		}
		return rec, nil
	}
	return assistpatch.Recovery{}, assistpatch.Unavailable()
}
func (e *Executor) readPatchPod(ctx context.Context, b nativebinding.RunBinding, h model.LiveHold) (assistpatch.Recovery, error) {
	var rec assistpatch.Recovery
	if h.AvailabilityUnknown || h.State != "held" {
		return rec, assistpatch.Unavailable()
	}
	if err := e.verifyHold(ctx, b, h); err != nil {
		return rec, err
	}
	err := e.patchRPC(ctx, h, "rehydrate", &rec)
	return rec, err
}
func matchesPatchPod(m assistpatch.Manifest, r stateport.Run, b nativebinding.RunBinding, h model.LiveHold) bool {
	return m.Run == r.ID && m.Commit == b.Revision.Commit && m.NativeUID == b.Workflow.UID && m.PodUID == h.PodUID && m.Version == r.Assistance.Patch.Version && m.Patch == r.Assistance.Patch.Digest
}
func (e *Executor) rebuildPatch(ctx context.Context, r stateport.Run, rec assistpatch.Recovery) (assistpatch.State, error) {
	if !rec.Valid() {
		return assistpatch.State{}, assistpatch.Unavailable()
	}
	b, _ := mainBinding(r)
	base, err := e.patchBase(ctx, b, patchPaths(rec.Files))
	if err != nil {
		return assistpatch.State{}, err
	}
	patch, err := assistpatch.DiffForFormat(base.Files, rec.Files, rec.Manifest.PatchFormat)
	p := r.Assistance.Patch
	if err != nil || sourcecontract.Digest(patch) != p.Digest || int64(len(patch)) != p.Size || !slices.Equal(assistpatch.Paths(rec.Files), p.Files) {
		return assistpatch.State{}, assistpatch.Unavailable()
	}
	head, err := e.config.Runs.AssistPatchHead(ctx, r.ID)
	if err != nil || head.AfterDigest != rec.Manifest.Chain {
		return assistpatch.State{}, assistpatch.Unavailable()
	}
	return assistpatch.State{CheckedDigest: rec.CheckedDigest, ExportParts: rec.ExportParts, Overlay: rec.Files, Base: base.Files, Patch: patch, PatchFormat: rec.Manifest.PatchFormat, SealedFormats: rec.SealedFormats, Metadata: p, Chain: rec.Manifest.Chain, Ignores: base.Ignores, IgnoredTracked: base.IgnoredTracked, Tracked: holdTrackedOutputs(r.Admission.Workflow, base.Tracked)}, nil
}
func patchPaths(files map[string]assistpatch.File) map[string]bool {
	wanted := map[string]bool{}
	for p := range files {
		wanted[p] = true
	}
	return wanted
}
func (e *Executor) foldHeldPatch(ctx context.Context, q HoldResumeRequest, w *wf.Workflow) error {
	r, err := e.config.Runs.Run(ctx, q.Binding.RunID)
	if err != nil {
		return err
	}
	if !heldHasMain(r, w, q.Hold) {
		if q.Patch != "" {
			return assistpatch.Refuse("hold has no delivered source")
		}
		return nil
	}
	err = e.patches.With(ctx, r.ID, func(s *assistpatch.State, _ bool) error { return e.prepareHeldPatch(ctx, q, w, s) })
	if err != nil && publicerr.Classify(err).ID == "assist_patch" {
		e.blockPatch(ctx, q)
	}
	return err
}
func (e *Executor) prepareHeldPatch(ctx context.Context, q HoldResumeRequest, w *wf.Workflow, s *assistpatch.State) error {
	r, err := e.config.Runs.Run(ctx, q.Binding.RunID)
	if err != nil {
		return err
	}
	if err = e.restorePatch(ctx, q.Binding, r, s); err != nil {
		return err
	}
	cycle, err := e.submittedCaptureCycle(ctx, q, r, *s)
	if err != nil {
		return err
	}
	if cycle.Patch.State == "sealed" {
		notifyPatchExport(q, *s, r)
		return e.ensureSealedCapture(ctx, q, r, sealedCapture{cycle: cycle, head: *s})
	}
	var capture assistpatch.Capture
	// Until the seal starts its durable writes, a refusal leaves the held
	// tree as the resume found it. After that, a retry must still find it.
	prepared, revert := false, q.Patch != ""
	defer func() {
		if !prepared {
			e.releaseHeldCapture(ctx, q, r, revert)
		}
	}()
	w, err = e.patchCaptureWorkflow(ctx, q.Binding, w)
	if err != nil {
		return err
	}
	// Freeze receipts before capture: later deliveries can replace a step's
	// receipt while the helper is sealing its tree.
	deliveries := e.patchDeliveries(ctx, r.ID)
	captured := e.config.Now()
	if err = e.patchRPC(ctx, q.Hold, "capture", &capture); err != nil {
		return err
	}
	if len(capture.Changes) == 0 && r.Assistance.Patch.Version == 0 {
		// An unchanged workspace needs no patch checkpoint or source policy.
		// Keep the helper frozen until dispatch without creating a chain head.
		prepared = true
		return nil
	}
	next, err := e.composeHeldPatch(ctx, r, *s, heldCapture{sequence: cycle.Sequence, capture: capture})
	if err != nil {
		return err
	}
	e.recordPatchExport(ctx, &next, patchExportCapture{run: r, request: q, before: *s, capture: capture})
	if err = e.sealHeldPatch(ctx, q, cycle, heldPatchFold{before: *s, next: next, durable: func() { revert = false }, source: patchFlight{run: r, workflow: w, captured: captured, changed: !bytes.Equal(s.Patch, next.Patch), deliveries: deliveries}}); err != nil {
		return err
	}
	*s = next
	notifyPatchExport(q, next, r)
	prepared = true
	return nil
}

func notifyPatchExport(q HoldResumeRequest, s assistpatch.State, r stateport.Run) {
	if q.ExportNote != nil {
		q.ExportNote(patchExportNote(s, r.StepNames()))
	}
}

// Preview can refuse a known conflict without running destructive cleanup.
// Only capture after quiescence can authorize sealing; an unavailable preview
// leaves that existing check in charge.
func (e *Executor) patchCaptureCycle(ctx context.Context, q HoldResumeRequest, r stateport.Run, s assistpatch.State) (model.AssistCycle, error) {
	cycle, err := e.config.Runs.AssistCycle(ctx, patchCycleQuery(q))
	if err != nil || cycle.Patch.State == "sealed" || s.Metadata.Version == 0 {
		return cycle, err
	}
	var capture assistpatch.Capture
	if err := e.patchRPC(ctx, q.Hold, "preview", &capture); err != nil {
		return cycle, nil
	}
	_, err = e.composeHeldPatch(ctx, r, s, heldCapture{sequence: cycle.Sequence, capture: capture})
	if err != nil && publicerr.Classify(err).Reason() == "patch conflicts with earlier fix" {
		return cycle, err
	}
	return cycle, nil
}

type heldPatchFold struct {
	before, next assistpatch.State
	source       patchFlight
	durable      func() // Called before the first durable write.
}

func (e *Executor) sealHeldPatch(ctx context.Context, q HoldResumeRequest, cycle model.AssistCycle, fold heldPatchFold) error {
	fold.source.heldStep = q.Hold.Step
	passed, inFlight, err := patchSourceInvalidation(ctx, fold.source)
	if err != nil {
		return err
	}
	if _, err = fold.next.Manifest(q.Binding.RunID, q.Binding.Revision.Commit, q.Binding.Workflow.UID, q.Hold.PodUID).Encode(); err != nil {
		return err
	}
	if fold.durable != nil {
		fold.durable()
	}
	if err = e.checkpointPatch(ctx, q, fold.before, fold.next); err != nil {
		return err
	}
	return e.savePatch(ctx, q, cycle, patchCheckpoint{patch: fold.next.Metadata, before: fold.before.Chain, after: fold.next.Chain, passed: passed, inFlight: inFlight})
}

type heldCapture struct {
	sequence int64
	capture  assistpatch.Capture
}

func (e *Executor) composeHeldPatch(ctx context.Context, r stateport.Run, s assistpatch.State, in heldCapture) (assistpatch.State, error) {
	if len(in.capture.Changes) == 0 {
		return s.Fold(in.sequence, in.capture, nil, s.Ignores)
	}
	wanted := patchPaths(s.Overlay)
	for p := range in.capture.Changes {
		wanted[p] = true
	}
	b, _ := mainBinding(r)
	base, err := e.patchBase(ctx, b, wanted)
	if err != nil {
		return assistpatch.State{}, err
	}
	s.IgnoredTracked, s.Tracked = base.IgnoredTracked, holdTrackedOutputs(r.Admission.Workflow, base.Tracked)
	return s.Fold(in.sequence, in.capture, base.Files, base.Ignores)
}
func patchCycleQuery(q HoldResumeRequest) stateport.HoldAction {
	return stateport.HoldAction{RunID: q.Binding.RunID, NodeID: q.Hold.NodeID, PodUID: q.Hold.PodUID, Cycle: &stateport.AssistCycleChange{NativeUID: q.Binding.Workflow.UID, Generation: q.Hold.Generation}}
}
func (e *Executor) blockPatch(ctx context.Context, q HoldResumeRequest) {
	cycle, err := e.config.Runs.AssistCycle(ctx, patchCycleQuery(q))
	if err == nil && cycle.Outcome == "open" && cycle.Patch.State != "sealed" {
		_ = e.savePatch(ctx, q, cycle, patchCheckpoint{patch: model.AssistPatch{State: "blocked"}})
	}
}

type patchCheckpoint struct {
	patch         model.AssistPatch
	before, after string
	passed        []string
	inFlight      []string
}

func (e *Executor) savePatch(ctx context.Context, q HoldResumeRequest, c model.AssistCycle, p patchCheckpoint) error {
	current, err := e.config.Runs.Run(ctx, q.Binding.RunID)
	if err != nil {
		return err
	}
	p.patch.Version = 0
	cause := ""
	if p.patch.State == "blocked" {
		cause = "patch_blocked"
	}
	if c.Actor == "" {
		c.Actor = "native"
	}
	participant := stateport.HoldParticipant(ctx)
	participant.At = e.config.Now().UTC()
	var attribution *model.HoldParticipant
	if p.patch.State == "sealed" && participant.Actor != "" {
		attribution = &participant
		c.Actor = participant.Actor
	}
	return e.config.Runs.Assist(ctx, stateport.Action{Actor: c.Actor}, stateport.HoldAction{Participant: attribution, RunID: current.ID, Step: q.Hold.Step, NodeID: q.Hold.NodeID, PodUID: q.Hold.PodUID, Kind: "cycle", Revision: current.Revision, Cycle: &stateport.AssistCycleChange{Operation: "checkpoint", NativeUID: q.Binding.Workflow.UID, Generation: q.Hold.Generation, Cause: cause, Patch: &p.patch, BeforeDigest: p.before, AfterDigest: p.after, PassedBeforePatch: p.passed, PrePatchInFlight: p.inFlight}})
}

func heldHasMain(r stateport.Run, w *wf.Workflow, h model.LiveHold) bool {
	// Resume has verified this node and the sealed spec. Resolve its declaration
	// with the same keys used by admission, including inline invocation keys.
	n := w.Status.Nodes[h.NodeID]
	scope, _ := n.GetTemplateScope()
	if n.TemplateRef != nil || scope != wf.ResourceScopeLocal {
		return false
	}
	t := nodeTemplate(w, n, admissioncontract.MaxNestingDepth)
	found := false
	_ = eachTemplate(w, func(candidate *wf.Template, key string) error {
		if n.TemplateName != "" && key != n.TemplateName || n.TemplateName == "" && candidate != t {
			return nil
		}
		for _, b := range r.Admission.SourceBindings {
			if b.Template == key && b.Descriptor.Kind == sourcecontract.Main {
				found = true
			}
		}
		return nil
	})
	return found
}

// Only declared outputs need extra tracked-path exceptions in the helper manifest.
func holdTrackedOutputs(w *wf.Workflow, tracked []string) []string {
	if w == nil {
		return tracked
	}
	var excludes []string
	_ = eachTemplate(w, func(t *wf.Template, _ string) error {
		main := holdMain(t)
		if main == nil {
			return nil
		}
		var paths []string
		if json.Unmarshal([]byte(argoworkflow.HoldOutputExcludes(t, main)), &paths) != nil {
			return nil // Unresolved output paths are unarmed at admission.
		}
		excludes = append(excludes, paths...)
		return nil
	})
	var out []string
	for _, p := range tracked {
		if slices.ContainsFunc(excludes, func(x string) bool {
			return p == x || strings.HasPrefix(p, x+"/")
		}) {
			out = append(out, p)
		}
	}
	return out
}
