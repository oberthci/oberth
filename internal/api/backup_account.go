package api

import (
	"context"
	"mime"
	"net/http"
	"time"
)

// accountToken takes only a bearer token without a client certificate. A
// projected token is far smaller than 64 KiB; a larger one is refused before
// any cluster call.
func accountToken(r *http.Request) (string, bool) {
	token, err := bearerToken(r, false)
	return token, err == nil && len(token) <= 64<<10 && (r.TLS == nil || len(r.TLS.PeerCertificates) == 0)
}

func (s *Server) accountBackup(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.draining.Load() {
		s.writeError(w, r, refusal("restarting"), 503)
		return
	}
	if s.config.AccountBackup == nil {
		s.writeError(w, r, refusal("forbidden"), 403)
		return
	}
	token, ok := accountToken(r)
	if !ok {
		s.writeError(w, r, refusal("auth"), 401)
		return
	}
	media, _, mediaErr := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mediaErr != nil || media != "application/json" || r.URL.RawQuery != "" {
		s.writeError(w, r, refusal("media"), 400)
		return
	}
	args, err := readBackupArgs(w, r)
	if err != nil {
		s.writeError(w, r, refusal("input"), 400)
		return
	}
	observing, stop := s.observationContext(r.Context())
	defer stop()
	ctx, cancel := context.WithTimeout(observing, 10*time.Minute)
	defer cancel()
	source, err := s.config.AccountBackup.Snapshot(ctx, r.RemoteAddr, token, args)
	if err != nil {
		s.writeError(w, r, err, 0)
		return
	}
	s.serveBackupStream(ctx, w, r, source)
}
