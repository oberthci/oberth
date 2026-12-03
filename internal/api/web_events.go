package api

import (
	"context"
	"github.com/oberthci/oberth/internal/apicontract"
	"net/http"
	"time"
)

type browserEventBatchKey struct{}

// Initial subscriptions must capture their cursor immediately. Resumed browser
// waits batch within the existing preparation budget and cancellation owner.
func batchBrowserEvents(ctx context.Context, input any) error {
	if args, ok := input.(*apicontract.EventsWaitArgs); !ok || args.AfterID == nil || ctx.Value(browserEventBatchKey{}) == nil {
		return nil
	}
	timer := time.NewTimer(250 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Browser event observation batches changes when resuming from a cursor. A serial
// follower cannot turn faster notifications into unbounded authenticated reads.
// Explicit reads and MCP observations keep their independent lifetimes.
func (s *Server) webEventWait(w http.ResponseWriter, r *http.Request, c apicontract.Caller) {
	t, ok := s.config.Registry.entries["events_wait"]
	if !ok {
		s.writeError(w, r, refusal("unknown"), 404)
		return
	}
	release, err := s.reserveCall(c, t.meta)
	if err != nil {
		s.writeError(w, r, err, 0)
		return
	}
	defer release()
	r = r.WithContext(context.WithValue(r.Context(), browserEventBatchKey{}, true))
	s.action("events_wait")(w, r, c) //nolint:contextcheck // The action derives its budget and drain context from this request.
}
