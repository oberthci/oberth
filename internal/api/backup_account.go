package api

import (
	"bufio"
	"context"
	"mime"
	"net/http"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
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
	raw, err := readBody(w, r, apicontract.AdminBytes)
	var args apicontract.DatabaseBackupArgs
	if err == nil {
		err = decode(raw, &args, apicontract.AdminBytes)
	}
	if err == nil {
		err = validateInput(args)
	}
	if err != nil {
		s.writeError(w, r, refusal("input"), 400)
		return
	}
	observing, stop := s.observationContext(r.Context())
	defer stop()
	ctx, cancel := context.WithTimeout(observing, 10*time.Minute)
	defer cancel()
	source, err := s.config.AccountBackup.Snapshot(ctx, r.RemoteAddr, token, args.MaxDatabaseBytes)
	if err != nil {
		s.writeError(w, r, err, 0)
		return
	}
	joined := make(chan struct{})
	go func() { defer close(joined); <-ctx.Done(); _ = source.Close() }()
	defer func() { cancel(); <-joined }()
	buffer := bufio.NewReader(source)
	if _, err := buffer.Peek(1); err != nil {
		s.writeError(w, r, err, 0)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="oberth-database-backup.tar"`)
	_ = s.copyStream(w, buffer)
}
