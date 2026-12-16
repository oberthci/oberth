package main

import (
	"context"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/installer"
)

func (a serverAdministration) egressStatus(ctx context.Context, part *apicontract.PartStatus) string {
	if a.owner.cluster.Kube == nil {
		return ""
	}
	probe, cancel := context.WithTimeout(ctx, statusProbeTimeout)
	defer cancel()
	drift, err := installer.RunEgressDrift(probe, a.owner.cluster.Kube, a.owner.c.config.PipelineNamespace)
	if err != nil {
		part.Ready, part.DisplayReason = false, "run egress inspection unavailable"
		part.Remedy = "Allow policy, EndpointSlice and node reads; run oberth upgrade."
	} else if drift.Remedy != "" {
		part.Ready, part.DisplayReason, part.Remedy = false, "run egress addresses changed", drift.Remedy
		return drift.Detail
	}
	return ""
}
