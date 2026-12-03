package api

import (
	"context"
	"github.com/oberthci/oberth/internal/apicontract"
	"net/http"
)

type browserEventBatchKey struct{}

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
