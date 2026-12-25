package api

import (
	"bufio"
	"context"
	"io"
	"mime"
	"net/http"
	"sync"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
)

func (s *Server) nativeStream(w http.ResponseWriter, r *http.Request, c apicontract.Caller) {
	ctx, cancelObservation := s.observationContext(r.Context())
	defer cancelObservation()
	r = r.WithContext(ctx)

	if s.config.Streams == nil || metricsOnly(c) {
		s.writeError(w, r, refusal("forbidden"), 403)
		return
	}
	var args apicontract.ContainerArgs
	schema := schemaForType[apicontract.ContainerArgs]()
	delete(schema["properties"].(apicontract.Schema), "follow")
	raw, err := queryObject(r, schema)
	if err == nil {
		err = decode(raw, &args, apicontract.RequestBytes)
	}
	if err == nil {
		err = validateInput(args)
	}
	if err != nil {
		s.writeError(w, r, err, 400)
		return
	}
	release, err := s.reserveStream("native", c.Actor.Identity)
	if err != nil {
		w.Header().Set("Retry-After", "1")
		s.writeError(w, r, err, 429)
		return
	}
	defer release()
	args.Follow = true
	sequence, err := s.checkLog(ctx, c, args)
	if err != nil {
		s.writeError(w, r, err, 0)
		return
	}
	source, err := s.config.Streams.OpenLog(r.Context(), c, args)
	if err != nil {
		s.writeError(w, r, err, 0)
		return
	}
	if err := s.recordAgentRead(ctx, c, "run.logs", args.ID); err != nil {
		_ = source.Close()
		s.writeError(w, r, err, 0)
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	joined := make(chan struct{})
	closeSource := sync.OnceFunc(func() { _ = source.Close() })
	go func() { defer close(joined); s.watchLog(ctx, logWatch{r, c, args, sequence, closeSource, cancel}) }()
	defer func() { cancel(); closeSource(); <-joined }()
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_ = s.copyStream(w, source)
}

type logWatch struct {
	request     *http.Request
	caller      apicontract.Caller
	args        apicontract.ContainerArgs
	sequence    int64
	closeSource func()
	cancel      context.CancelFunc
}

func (s *Server) watchLog(ctx context.Context, state logWatch) {
	r, c, cancel := state.request, state.caller, state.cancel
	defer cancel()
	defer state.closeSource()
	ticks, stop := s.config.Runtime.Ticker(time.Second)
	defer stop()
	lastAuth := s.config.Runtime.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.drain:
			return
		case <-ticks:
			if sequence, err := s.checkLog(ctx, c, state.args); err != nil || sequence != state.sequence {
				return
			}
			bridge := c.AgentLease.ID != "" && c.AgentLease.Source != "cli"
			if bridge || s.config.Runtime.Now().Sub(lastAuth) >= 30*time.Second {
				if !s.stillAuthorized(r, c) {
					return
				}
				lastAuth = s.config.Runtime.Now()
			}
		}
	}
}
func (s *Server) checkLog(ctx context.Context, c apicontract.Caller, args apicontract.ContainerArgs) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return s.config.Streams.CheckLog(ctx, c, args)
}
func (s *Server) copyStream(w http.ResponseWriter, source io.Reader) error {
	ctrl := http.NewResponseController(w)
	if err := ctrl.SetWriteDeadline(time.Time{}); err != nil {
		return err
	}
	buf := make([]byte, 32<<10)
	for {
		n, err := source.Read(buf)
		if n > 0 {
			if deadlineErr := ctrl.SetWriteDeadline(s.config.Runtime.Now().Add(logWriteTimeout)); deadlineErr != nil {
				return deadlineErr
			}
			if _, writeErr := w.Write(buf[:n]); writeErr != nil {
				return writeErr
			}
			if flushErr := ctrl.Flush(); flushErr != nil {
				return flushErr
			}
			if deadlineErr := ctrl.SetWriteDeadline(time.Time{}); deadlineErr != nil {
				return deadlineErr
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func (s *Server) backup(w http.ResponseWriter, r *http.Request, c apicontract.Caller) {
	ctx, cancelObservation := s.observationContext(r.Context())
	defer cancelObservation()
	r = r.WithContext(ctx)

	if !apicontract.Admin.Allows(c.Actor) || s.config.Streams == nil {
		s.writeError(w, r, refusal("forbidden"), 403)
		return
	}
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" || r.URL.RawQuery != "" {
		s.writeError(w, r, refusal("media"), 400)
		return
	}
	args, err := readBackupArgs(w, r)
	if err != nil {
		s.writeError(w, r, err, 400)
		return
	}
	source, err := s.config.Streams.Backup(ctx, c, args)
	if err != nil {
		s.writeError(w, r, err, 0)
		return
	}
	s.serveBackupStream(ctx, w, r, source)
}

func readBackupArgs(w http.ResponseWriter, r *http.Request) (apicontract.DatabaseBackupArgs, error) {
	raw, err := readBody(w, r, apicontract.AdminBytes)
	var args apicontract.DatabaseBackupArgs
	if err == nil {
		err = decode(raw, &args, apicontract.AdminBytes)
	}
	if err == nil {
		err = validateInput(args)
	}
	return args, err
}

// Close the source on cancellation even while the first read is blocked.
// Wait for one byte before committing the download headers.
func (s *Server) serveBackupStream(ctx context.Context, w http.ResponseWriter, r *http.Request, source io.ReadCloser) {
	ctx, cancel := context.WithCancel(ctx)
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
