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
	ctx, cancel := s.observationContext(r.Context())
	defer cancel()
	timer := time.NewTimer(100 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
		s.writeError(w, r, ctx.Err(), 0)
		return
	}
	s.action("events_wait")(w, r.WithContext(ctx), c)
}
