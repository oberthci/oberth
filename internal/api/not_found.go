package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
)

type lookupKey struct{}
type lookupScope struct {
	server, identity string
	enabled          bool
}

func (s *Server) lookupContext(ctx context.Context, r *http.Request, c apicontract.Caller) context.Context {
	scheme := "http"
	if r.TLS != nil || r.URL.Scheme == "https" {
		scheme = "https"
	}
	server := scheme + "://" + r.Host
	if len(s.config.BrowserOrigins) > 0 && s.config.BrowserOrigins[0] != "" {
		server = s.config.BrowserOrigins[0]
	}
	scope := lookupScope{server: server, identity: c.Actor.Identity, enabled: r.URL.Path == "/api/runs" || r.URL.Path == "/api/issues" || strings.HasPrefix(r.URL.Path, "/api/runs/") || strings.HasPrefix(r.URL.Path, "/api/issues/")}
	return context.WithValue(ctx, lookupKey{}, scope)
}

func withLookupTool(ctx context.Context, name string) context.Context {
	scope, ok := ctx.Value(lookupKey{}).(lookupScope)
	if !ok {
		return ctx
	}
	scope.enabled = strings.HasPrefix(name, "run_") || strings.HasPrefix(name, "issue_") || name == "wait" || name == "logs" || name == "status"
	return context.WithValue(ctx, lookupKey{}, scope)
}

func lookupDetail(ctx context.Context, e *publicerr.Error) *publicerr.Error {
	scope, ok := ctx.Value(lookupKey{}).(lookupScope)
	if !ok || !scope.enabled || e.Code() != publicerr.NotFound {
		return e
	}
	// The request's own server and caller are independent of target existence.
	copy := *e
	e = &copy
	detail := fmt.Sprintf("Server: %q\nIdentity: %q", scope.server, scope.identity)
	if e.Detail != "" {
		e.Detail += "\n"
	}
	e.Detail += detail
	return e
}
