package argojob

import (
	"context"
	"errors"
	"io"
	"sync"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
)

// AssistDelivery comes from the authenticated source owner in composition.
type AssistDelivery struct {
	RunID, Namespace, Workflow, UID, PodUID string
	AssistRequested                         bool
}
type AssistOverlay struct {
	Body      io.ReadCloser
	Manifest  []byte
	ByteDelta int64
}

// AssistStage transforms only the actual assisted run's main source. Pins and
// ordinary fresh runs keep their sealed source stream.
func (e *Executor) AssistStage(ctx context.Context, d AssistDelivery, b sourcecontract.Binding, body io.ReadCloser) (AssistOverlay, error) {
	stage := AssistOverlay{Body: body}
	if b.Descriptor.Kind != sourcecontract.Main || !d.AssistRequested {
		return stage, nil
	}
	id := d.RunID
	fresh := false
	err := e.patches.Delivery(ctx, id, func(s *assistpatch.State, _ bool) error {
		// Decide under the same gate held throughout capture and durable sealing.
		// A delivery starting inside that window must observe the sealed head.
		r, err := e.config.Runs.Run(ctx, id)
		if err != nil {
			e.assistDeliveryWarning(ctx, id, "assist run read failed", err)
			return err
		}
		if !r.Origin.AssistRequested {
			e.assistDeliveryWarning(ctx, id, "assist request changed", nil)
			return assistpatch.Unavailable()
		}
		fresh = r.Assistance.Patch.Version == 0 && (r.Assistance.Patch.State == "" || r.Assistance.Patch.State == "none")
		if fresh {
			// Policy failures disable capture, while sealed source still loads.
			stage.Manifest = e.freshAssistManifest(ctx, d, assistDeliverySource{binding: b, run: r}, s)
		}
		return nil
	})
	if err != nil || fresh {
		return stage, err
	}
	return e.patchedAssistStage(ctx, d, b, body)
}

func (e *Executor) patchedAssistStage(ctx context.Context, d AssistDelivery, b sourcecontract.Binding, body io.ReadCloser) (AssistOverlay, error) {
	stage := AssistOverlay{Body: body}
	id := d.RunID
	if d.PodUID == "" {
		e.assistDeliveryWarning(ctx, id, "assist Pod identity missing", nil)
		return stage, assistpatch.Unavailable()
	}
	reason := "assist patch reservation failed"
	err := e.patches.With(ctx, id, func(s *assistpatch.State, _ bool) error {
		reason = "assist run read failed"
		r, err := e.config.Runs.Run(ctx, id)
		if err != nil {
			return err
		}
		if !r.Origin.AssistRequested {
			reason = "assist request changed"
			return assistpatch.Unavailable()
		}
		binding := nativebinding.RunBinding{RunID: r.ID, RepositoryID: r.RepositoryID, Revision: b.Revision, Ref: r.Ref, Trigger: string(r.Origin.Trigger), Identity: r.Admission.Digest, SpecSHA256: r.Admission.SpecDigest, Workflow: nativebinding.Object{Namespace: d.Namespace, Name: d.Workflow, UID: d.UID}}
		reason = "assist patch recovery failed"
		if err = e.restorePatch(ctx, binding, r, s); err != nil {
			return err
		}
		if s.Ignores == nil {
			reason = "assist policy read failed"
			var base assistpatch.Base
			base, err = e.patchBase(ctx, b, nil)
			if err != nil {
				return err
			}
			s.Ignores, s.IgnoredTracked, s.Tracked = base.Ignores, base.IgnoredTracked, holdTrackedOutputs(r.Admission.Workflow, base.Tracked)
		}
		reason = "assist manifest encode failed"
		manifest, err := s.Manifest(id, b.Revision.Commit, d.UID, d.PodUID).Encode()
		if err != nil {
			return err
		}
		stage.Manifest = manifest
		reason = "assist overlay failed"
		return e.overlayStage(ctx, s, &stage)
	})
	if err != nil {
		e.assistDeliveryWarning(ctx, id, reason, err)
	}
	return stage, err
}

type assistDeliverySource struct {
	binding sourcecontract.Binding
	run     stateport.Run
}

func (e *Executor) freshAssistManifest(ctx context.Context, d AssistDelivery, source assistDeliverySource, cached *assistpatch.State) []byte {
	if d.PodUID == "" {
		e.assistDeliveryWarning(ctx, d.RunID, "assist Pod identity missing", nil)
		return nil
	}
	b, r := source.binding, source.run
	if !cached.PolicyChecked {
		base, err := e.patchBase(ctx, b, nil)
		if err != nil {
			// Sealed-source bounds are fixed; transport and cancellation failures
			// must allow the next physical Pod to try policy preparation again.
			cached.PolicyChecked = fixedAssistPolicyRefusal(err)
			if cached.PolicyChecked {
				cached.PolicyErr = err
			}
			e.assistDeliveryWarning(ctx, d.RunID, "assist policy read failed", err)
			return nil
		}
		cached.PolicyChecked, cached.PolicyErr = true, nil
		cached.Ignores, cached.IgnoredTracked, cached.Tracked = base.Ignores, base.IgnoredTracked, holdTrackedOutputs(r.Admission.Workflow, base.Tracked)
	}
	if cached.PolicyErr != nil {
		e.assistDeliveryWarning(ctx, d.RunID, "assist policy read failed", cached.PolicyErr)
		return nil
	}
	// The durable head is empty even if an unaccepted candidate is cached.
	s := assistpatch.Empty()
	s.Ignores, s.IgnoredTracked, s.Tracked = cached.Ignores, cached.IgnoredTracked, cached.Tracked
	manifest, err := s.Manifest(d.RunID, b.Revision.Commit, d.UID, d.PodUID).Encode()
	if err != nil {
		e.assistDeliveryWarning(ctx, d.RunID, "assist manifest encode failed", err)
		return nil
	}
	return manifest
}

func fixedAssistPolicyRefusal(err error) bool {
	switch publicerr.Classify(err).Reason() {
	case "assist inventory too large", "patch file type unsupported", "patch exceeds byte bound", "assist ignore rules too large", assistpatch.FileBoundsReason:
		return true
	}
	return false
}

func (e *Executor) assistDeliveryWarning(ctx context.Context, id, reason string, cause error) {
	if inner := errors.Unwrap(cause); inner != nil {
		cause = inner
	}
	detail := ""
	if cause != nil {
		detail = cause.Error()
	}
	e.config.Logger.WarnContext(ctx, "assist source delivery", "run_id", id, "reason", reason, "cause", detail)
}
func (e *Executor) overlayStage(ctx context.Context, s *assistpatch.State, stage *AssistOverlay) error {
	if len(s.Overlay) == 0 {
		return nil
	}
	for p, f := range s.Overlay {
		stage.ByteDelta += int64(len(f.Data) - len(s.Base[p].Data))
	}
	release, err := e.patches.Pin(*s)
	if err != nil {
		return err
	}
	stage.Body = &assistDeliveryBody{ReadCloser: assistpatch.Rewrite(ctx, stage.Body, s.Overlay), release: release}
	return nil
}

type assistDeliveryBody struct {
	io.ReadCloser
	once    sync.Once
	release func()
}

func (b *assistDeliveryBody) Close() error {
	err := b.ReadCloser.Close()
	b.once.Do(b.release)
	return err
}
