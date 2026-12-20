package argojob

import (
	"context"
	"encoding/json"
	"maps"
	"slices"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/publicerr"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/util/retry"
)

const (
	holdGoOnAnnotation = "oberth.ci/hold-go-on"
	goOnOperation      = "go-on"
)

type goOnChoice struct {
	Node       string `json:"node"`
	UID        string `json:"uid"`
	Generation int64  `json:"generation"`
}

// HoldGoOn records the server's authorized choice before dispatch. The
// observer waits for the matching helper receipt before lifting any pause.
func (e *Executor) HoldGoOn(ctx context.Context, b nativebinding.RunBinding, h model.LiveHold) error {
	if err := e.verifyHold(ctx, b, h); err != nil {
		return err
	}
	// The release is already recorded. A concurrent Workflow write only means
	// the choice must be marked on the newer version.
	stale := func(err error) bool { return apierrors.IsInvalid(err) || apierrors.IsConflict(err) }
	if err := retry.OnError(retry.DefaultRetry, stale, func() error {
		w, err := e.config.Workflows.Get(ctx, b.Workflow.Name, meta.GetOptions{})
		if err != nil {
			return err
		}
		if err = verifyWorkflow(b, w); err != nil {
			return err
		}
		return e.markGoOn(ctx, w, h)
	}); err != nil {
		return err
	}
	return e.releaseHold(ctx, h, goOnOperation)
}

func (e *Executor) markGoOn(ctx context.Context, w *wf.Workflow, h model.LiveHold) error {
	choices := nodeList[goOnChoice](w.Annotations, holdGoOnAnnotation)
	choice := goOnChoice{h.NodeID, h.PodUID, h.Generation}
	if slices.Contains(choices, choice) {
		return nil
	}
	choices = slices.DeleteFunc(choices, func(c goOnChoice) bool { return c.Node == h.NodeID })
	if len(choices) >= maxPausedHolds {
		return publicerr.New(publicerr.Conflict, "Too many held steps go on without a fix.", "Release with another category.", nil)
	}
	raw, err := json.Marshal(append(choices, choice))
	if err != nil {
		return err
	}
	annotations := maps.Clone(w.Annotations)
	annotations[holdGoOnAnnotation] = string(raw)
	_, err = e.patchUpstream(ctx, w, []map[string]any{{"op": "add", "path": "/metadata/annotations", "value": annotations}})
	return err
}

func goOnReleased(w *wf.Workflow, node string, r *holdTerminalResult) bool {
	return r.GoOn && slices.Contains(nodeList[goOnChoice](w.Annotations, holdGoOnAnnotation), goOnChoice{node, r.PodUID, r.Generation})
}
