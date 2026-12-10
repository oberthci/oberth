package argojob

import (
	"context"
	"strings"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/runlog"
)

func (e *Executor) patchOperation(ctx context.Context, h model.LiveHold, op, id string) ([]string, error) {
	command := holdOperation(h, op, id)
	if op == "unseal" || op == "apply" || op == "capture-result" && strings.HasPrefix(id, "patch-apply-") {
		return command, nil
	}
	digest := ""
	if e.config.Infrastructure != nil {
		r, err := e.config.Runs.Run(ctx, h.RunID)
		if err != nil {
			return nil, err
		}
		receipts, err := e.config.Infrastructure.Deliveries(ctx, h.RunID)
		if err != nil {
			return nil, assistpatch.CaptureUnavailable()
		}
		for _, d := range receipts {
			if matchesAssistManifest(d, h, r.Origin.NativeUID()) {
				digest = d.AssistManifestDigest
			}
		}
	}
	return append(command, "--manifest-digest", digest), nil
}

func matchesAssistManifest(d runlog.InfrastructureReceipt, h model.LiveHold, native string) bool {
	return d.RunID == h.RunID && d.WorkflowUID == native && d.NodeID == h.NodeID && d.Step == h.Step && d.PodUID == h.PodUID && d.Kind == "source" && d.Delivered && !d.Uncertain && d.AssistManifestKnown
}
