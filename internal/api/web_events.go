package api

import (
	"github.com/oberthci/oberth/internal/apicontract"
	"net/http"
)

// Browser event observation retains its separate, bounded HTTP lifetime.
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
	s.action("events_wait")(w, r, c)
}
