package argojob

import (
	"context"
	"io"
	"sync"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/sourcecontract"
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
	if d.PodUID == "" {
		return stage, assistpatch.Unavailable()
	}
	err := e.patches.With(ctx, id, func(s *assistpatch.State, _ bool) error {
		r, err := e.config.Runs.Run(ctx, id)
		if err != nil {
			return err
		}
		if !r.Origin.AssistRequested {
			return assistpatch.Unavailable()
		}
		binding := nativebinding.RunBinding{RunID: r.ID, RepositoryID: r.RepositoryID, Revision: b.Revision, Ref: r.Ref, Trigger: string(r.Origin.Trigger), Identity: r.Admission.Digest, SpecSHA256: r.Admission.SpecDigest, Workflow: nativebinding.Object{Namespace: d.Namespace, Name: d.Workflow, UID: d.UID}}
		if err = e.restorePatch(ctx, binding, r, s); err != nil {
			return err
		}
		if s.Ignores == nil {
			var base assistpatch.Base
			base, err = e.patchBase(ctx, b, nil)
			if err != nil {
				return err
			}
			s.Ignores, s.IgnoredTracked, s.Tracked = base.Ignores, base.IgnoredTracked, holdTrackedOutputs(r.Admission.Workflow, base.Tracked)
		}
		manifest, err := s.Manifest(id, b.Revision.Commit, d.UID, d.PodUID).Encode()
		if err != nil {
			return err
		}
		stage.Manifest = manifest
		return e.overlayStage(ctx, s, &stage)
	})
	return stage, err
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
