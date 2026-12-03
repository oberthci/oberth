package api

import (
	"github.com/oberthci/oberth/internal/apicontract"
	"net/http"
	"time"
)

// Browser event observation batches changes before reading. A serial follower
// cannot turn faster notifications into an unbounded rate of authenticated reads.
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
	timer := time.NewTimer(100 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-r.Context().Done():
		s.writeError(w, r, r.Context().Err(), 0)
		return
	case <-s.observers.Done():
		s.writeError(w, r, refusal("restarting"), http.StatusServiceUnavailable)
		return
	}
	s.action("events_wait")(w, r, c) //nolint:contextcheck // The action derives its budget and drain context from this request.
}
