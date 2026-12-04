package main

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/sourcedelivery"
	"github.com/oberthci/oberth/internal/stateport"
)

// The mandatory init sends no selectors or verdict. TokenReview and live native
// ownership identify the physical Pod; finishing still decides its hold state.
func (o *serverOwners) podEvidenceHandler(authenticate func(context.Context, string) (sourcedelivery.Caller, error)) http.Handler {
	authenticateBounded := o.boundedDeliveryAuthentication(authenticate)
	slots := deliverySlots{limit: max(1, o.settings.SourceClientBurst/3), pods: map[string]int{}, runs: map[string]int{}}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if r.ContentLength != 0 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		header := r.Header.Get("Authorization")
		if !strings.HasPrefix(header, "Bearer ") || len(header) <= 7 || len(header) > 8192 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		caller, err := authenticateBounded(ctx, remoteHost(r), strings.TrimPrefix(header, "Bearer "))
		if err != nil {
			secretDeliveryRefusal(w, err)
			return
		}
		if err := o.registerPodEvidence(ctx, caller, &slots); err != nil {
			secretDeliveryRefusal(w, err)
			return
		}
		if deadline := sourcedelivery.PodDeadline(caller.Pod); !deadline.IsZero() {
			w.Header().Set(sourcedelivery.PodDeadlineHeader, deadline.Format(time.RFC3339Nano))
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

func (o *serverOwners) registerPodEvidence(ctx context.Context, caller sourcedelivery.Caller, slots *deliverySlots) error {
	identity, err := o.deliveryIdentity(ctx, caller)
	if err != nil {
		return brokerIdentityFailure(err)
	}
	if !slots.acquire(identity) {
		return &sourcedelivery.Failure{Code: "unavailable"}
	}
	defer slots.release(identity)
	run, err := o.deliveryRun(ctx, identity.RunID)
	if err != nil {
		return &sourcedelivery.Failure{Code: "unavailable"}
	}
	if terminalRun(run.Status) || run.Origin.NativeUID() != identity.WorkflowUID || run.Admission.Identity.Namespace != caller.Namespace || !podEvidencePlan(run, identity.Step) {
		return &sourcedelivery.Failure{Code: "forbidden"}
	}
	done, err := o.c.logs.BeginDelivery(ctx, identity.RunID)
	if err != nil {
		return &sourcedelivery.Failure{Code: "unavailable"}
	}
	defer done()
	identity.Kind, identity.Delivered = "pod", true
	identity.StartedAt, identity.FinishedAt = o.c.clock.Now(), o.c.clock.Now()
	if err := o.persistDelivery(ctx, identity); err != nil {
		return &sourcedelivery.Failure{Code: "unavailable"}
	}
	return nil
}

func podEvidencePlan(r stateport.Run, path string) bool {
	armed := false
	for _, entry := range r.Admission.Plan.Entries {
		armed = armed || entry.HoldArmed
	}
	return armed && stateport.NativePlanPath(r.Admission.Plan, path)
}
