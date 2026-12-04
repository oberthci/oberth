package sourcedelivery

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/oberthci/oberth/internal/assistpatch"
)

func (s *Server) load(ctx context.Context, w http.ResponseWriter, r *http.Request, request LoadRequest) {
	scope := &deliveryScope{}
	ctx = context.WithValue(ctx, deliveryScopeID{}, scope)
	defer scope.close()
	started := s.config.Now()
	run, binding, index, err := s.authorize(ctx, r.Header.Get("Authorization"), request)
	if err != nil {
		s.failure(w, err)
		return
	}
	waited, err := s.transferSlot(ctx, Caller{Namespace: run.Namespace, Workflow: run.Workflow, UID: run.UID})
	if err != nil {
		s.failure(w, err)
		return
	}
	defer func() { <-s.transfers }()
	defer s.config.Permits.Enter(Transfer)()
	if waited {
		// A request waiting for capacity cannot use its old Pod/run decision.
		run, binding, index, err = s.authorize(ctx, r.Header.Get("Authorization"), request)
		if err != nil {
			s.failure(w, err)
			return
		}
	}
	staged, err := s.config.Stage(ctx, binding)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			err = &terminalFailure{s.recordFailure(ctx, run.caller, started, err)}
		}
		s.failure(w, err)
		return
	}
	if s.config.Overlay != nil {
		overlaid, overlayErr := s.config.Overlay(ctx, run, binding, staged)
		if overlayErr != nil {
			_ = staged.Body.Close()
			s.failure(w, &Failure{Code: "gone", Message: assistpatch.UnavailableReason})
			return
		}
		staged = overlaid
	}
	load := transfer{request: request, admission: run.Admission.Digest, index: index, stage: staged}
	load.stage.Body = &failureReader{ReadCloser: staged.Body, fail: func(err error) error { return s.recordFailure(ctx, run.caller, started, err) }}
	load.success = func(receipt LoadReceipt) error {
		if s.config.RecordSuccess != nil {
			return s.config.RecordSuccess(deliveryContext(ctx), run.caller, started, receipt)
		}
		return nil
	}
	if err := s.checkStagedAuthorization(ctx, r.Header.Get("Authorization"), load); err != nil {
		_ = staged.Body.Close()
		s.failure(w, err)
		return
	}
	if deadline := PodDeadline(run.caller.Pod); !deadline.IsZero() {
		w.Header().Set(PodDeadlineHeader, deadline.Format(time.RFC3339Nano))
	}
	s.send(ctx, w, load)
}

func (s *Server) startDelivery(ctx context.Context, caller Caller) (context.Context, func(), error) {
	if s.config.BeginDelivery != nil {
		return s.config.BeginDelivery(ctx, caller)
	}
	return ctx, func() {}, nil
}
