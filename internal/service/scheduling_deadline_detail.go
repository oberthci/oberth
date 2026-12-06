package service

import (
	"slices"
	"time"

	"github.com/oberthci/oberth/internal/stepmodel"
)

// Pending and deadline views share the same disclosure boundary and Pod fact.
func schedulingNodeDetail(opaque string, d *stepmodel.NativeDiagnostic, finishedAt *time.Time) (string, *stepmodel.NativeDiagnostic) {
	copy := &stepmodel.NativeDiagnostic{Cause: d.Cause, Source: d.Source}
	detail := schedulingDescription("node")
	if d.Cause == "node_deadline" {
		detail = "The native deadline expired before any container started."
	}
	if d.TransitionAt != nil {
		copy.TransitionAt = new(*d.TransitionAt)
		detail += "\nReported at " + d.TransitionAt.UTC().Format(time.RFC3339) + "."
	}
	detail, copy = nativeConstraintDetail(detail, copy, d.Constraints)
	copy.ResourceWait = publicResourceWait(d, copy.Constraints)
	if schedulerResourceMessage(opaque) {
		detail += "\n" + opaque
	}
	if d.Cause == "node_deadline" {
		if copy.TransitionAt != nil {
			finishedAt = copy.TransitionAt
		}
		detail += schedulingDeadlineLines(copy, finishedAt)
	}
	return detail, copy
}

func schedulingDeadlineLines(d *stepmodel.NativeDiagnostic, finishedAt *time.Time) string {
	w := d.ResourceWait
	detail := "\nScheduling wait duration unavailable."
	if w != nil && !w.Since.IsZero() && finishedAt != nil && !finishedAt.Before(w.Since) {
		detail = "\nWaited " + waitDuration(finishedAt.Sub(w.Since)) + " for scheduling."
	}
	if w == nil {
		return detail + "\nPod resource requests unavailable."
	}
	if w.Resource == "node" {
		if len(d.Constraints) > 0 {
			return detail + "\nReview the scheduling constraints shown above."
		}
		return detail + "\nReview this Pod’s placement constraints in YAML."
	}
	name := "memory"
	if w.Resource == "cpu" {
		name = "CPU"
	}
	if w.Request > 0 {
		detail += "\nPod requested " + waitQuantity(w.Request, w.Resource) + " " + name + " (including the Argo sidecar)."
	} else {
		detail += "\nPod resource requests unavailable."
	}
	requests := name + " request"
	if slices.Contains(d.Constraints, "cpu") && slices.Contains(d.Constraints, "memory") {
		requests = "CPU and memory requests"
	}
	return detail + "\nLower the " + requests + " in YAML to typical use if appropriate."
}
