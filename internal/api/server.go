package api

import (
	"context"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/runtimeconfig"
	"github.com/oberthci/oberth/internal/stateport"
)

// Config supplies transport dependencies. Source is returned only from the
// separate SourceHandler; it is never mounted in the user listener.
type Config struct {
	AgentLeases   stateport.AgentLeases
	IssueSessions stateport.IssueSessions
	Capacity      *runtimeconfig.Capacity
	Version       string
	// BrowserOrigins retain the primary-origin policy for every credential type.
	BrowserOrigins []string
	// BearerBrowserOrigins apply only to bearer-authenticated MCP and event requests.
	BearerBrowserOrigins []string
	Auth                 Authenticator
	Views                apicontract.Views
	Observations         apicontract.Observations
	Registry             *Registry
	Streams              Streams
	AccountBackup        AccountSnapshot
	Enroll               apicontract.Handler[model.InviteRedemption, model.InviteCertificate]
	Runtime              Runtime
	Classify             Classifier
	Diagnostics          Diagnostics
	FailureLog           *slog.Logger
	Ready                func(context.Context) error
	Live                 func(context.Context) error
	Metrics              func(context.Context, apicontract.Caller) (string, error)
	Source               http.Handler
	MaximumWait          time.Duration
}

type Server struct {
	presence        agentPresence
	forms           decisionForms
	observers       context.Context
	cancelObservers context.CancelFunc
	ui              uiBundle
	skill           ciSkill
	config          Config
	mux             *http.ServeMux
	draining        atomic.Bool
	drain           chan struct{}
	drainOnce       sync.Once
	reservations    reservations
	commands        commandRequests
}

func New(c Config) (*Server, error) {
	if err := validateConfig(c); err != nil {
		return nil, err
	}
	if c.Version == "" {
		c.Version = "(devel)"
	}
	capacity, err := runtimeconfig.ResolveCapacity(c.Capacity)
	if err != nil {
		return nil, refusal("capacity")
	}
	c.Capacity = &capacity
	c.BrowserOrigins, err = browserOrigins(c.BrowserOrigins)
	if err != nil {
		return nil, err
	}
	c.BearerBrowserOrigins, err = browserOrigins(c.BearerBrowserOrigins)
	if err != nil {
		return nil, err
	}
	if c.MaximumWait == 0 {
		c.MaximumWait = 600 * time.Second
	}

	registry := *c.Registry
	registry.maximumWait = c.MaximumWait
	c.Registry = &registry
	shutdown, cancelShutdown := context.WithCancel(context.Background())
	s := &Server{presence: agentPresence{started: c.Runtime.Now(), now: c.Runtime.Now}, config: c, mux: http.NewServeMux(), drain: make(chan struct{}), observers: shutdown, cancelObservers: cancelShutdown}

	if !nilHandler(c.IssueSessions) {
		s.presence.storage = c.IssueSessions
		var sessions map[string]stateport.IssueSessionRecord
		sessions, err = c.IssueSessions.LoadIssueSessions(shutdown)
		s.presence.sessions = make(map[string]leaseConnection, len(sessions))
		for key, record := range sessions {
			s.presence.sessions[key] = leaseConnection{IssueSessionRecord: record}
		}
		if err != nil {
			cancelShutdown()
			return nil, err
		}
	}

	s.ui, err = loadUI()
	if err != nil {
		cancelShutdown()
		return nil, err
	}
	s.skill, err = loadCISkill(c.Version)
	if err != nil {
		cancelShutdown()
		return nil, err
	}
	s.reservations.counts = map[string]int{}
	s.routes()
	return s, nil
}
func (s *Server) Handler() http.Handler { return s.writeBound(http.HandlerFunc(s.serveUIOrAPI)) }
func (s *Server) SourceHandler() http.Handler {
	if s.config.Source == nil {
		return http.NotFoundHandler()
	}
	return s.writeBound(s.config.Source)
}

// BeginDrain withdraws readiness before refusing work and waking observers.
func (s *Server) BeginDrain() {
	s.draining.Store(true)
	s.drainOnce.Do(func() { close(s.drain); s.cancelObservers() })
}

// SessionEnds lets work outside a request, such as the native observer asking
// whether an agent waits for a hold, skip waits of sessions that ended.
func (s *Server) SessionEnds() stateport.SessionEnds { return &s.presence }

type endpoint func(http.ResponseWriter, *http.Request, apicontract.Caller)

func (s *Server) private(fn endpoint) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if s.draining.Load() {
			s.writeError(w, r, refusal("restarting"), 503)
			return
		}

		c, err := s.authenticate(r)
		if err != nil {
			status := 503
			if s.config.Classify(err).Code() == "forbidden" {
				status = 401
			}
			s.writeError(w, r, err, status)
			return
		}
		ctx := withAgentLease(r.Context(), c)
		if isAgentLogRoute(r.Pattern) {
			if err := s.renewAgentLease(ctx, c, "run_logs"); err != nil {
				s.writeError(w, r, err, 0)
				return
			}
		}
		ctx = apicontract.WithNativeLogReservation(apicontract.WithAgentPresence(s.lookupContext(ctx, r, c), &s.presence), func() (func(), error) {
			return s.reserveStream("native", c.Actor.Identity)
		})
		if s.config.AgentLeases != nil {
			ctx = apicontract.WithAgentRoster(ctx, s.bookedAgents)
		}
		fn(w, r.WithContext(stateport.WithSessionEnds(ctx, &s.presence)), c)
	}
}
func (s *Server) routes() {
	s.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		s.writeJSON(w, r, jsonReply{200, apicontract.SystemStatus{Ready: true}, apicontract.ResponseBytes})
	})
	s.mux.HandleFunc("GET /livez", s.probe(s.config.Live, false))
	s.mux.HandleFunc("GET /readyz", s.probe(s.config.Ready, true))
	s.mux.HandleFunc("POST /mcp", s.mcpPrivate(s.mcp))
	s.mux.HandleFunc("POST /api/events/wait", s.mcpPrivate(s.leasedEndpoint("events_wait", s.webEventWait)))
	s.mux.HandleFunc("POST "+apicontract.CommandLeaseEndPath, s.mcpPrivate(s.commandLeaseEnd))
	s.mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Allow", "POST")
		s.writeError(w, r, refusal("mcpMethod"), http.StatusMethodNotAllowed)
	})
	s.mux.HandleFunc("POST /mcp/enroll", s.mcpOrigin(s.enrollment, nil))
	s.mux.HandleFunc("POST /api/admin/{action}", s.private(s.admin))
	s.mux.HandleFunc("POST /api/backup/database", s.accountBackup)
	s.mux.HandleFunc("GET /metrics", s.private(s.metrics))
	s.mux.HandleFunc("GET /api/runs/{run}/containerlog/stream", s.private(s.leasedEndpoint("run_logs", s.nativeStream)))
	s.readRoutes()
	s.uiRoutes()
	s.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { s.writeError(w, r, refusal("unknown"), 404) })
}
func (s *Server) probe(check func(context.Context) error, ready bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if ready && s.draining.Load() {
			s.writeError(w, r, refusal("restarting"), 503)
			return
		}
		if check != nil {
			if err := check(r.Context()); err != nil {
				s.writeError(w, r, err, 503)
				return
			}
		}
		s.writeJSON(w, r, jsonReply{200, apicontract.SystemStatus{Ready: true}, apicontract.ResponseBytes})
	}
}
func (s *Server) metrics(w http.ResponseWriter, r *http.Request, c apicontract.Caller) {
	if !apicontract.Metrics.Allows(c.Actor) {
		s.writeError(w, r, refusal("forbidden"), 403)
		return
	}
	if s.config.Metrics == nil {
		s.writeError(w, r, refusal("unknown"), 404)
		return
	}
	value, err := s.config.Metrics(r.Context(), c)
	if err != nil {
		s.writeError(w, r, err, 0)
		return
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	_, _ = w.Write([]byte(value))
}

func validateConfig(c Config) error {
	if nilHandler(c.Auth) || c.Registry == nil || c.Classify == nil || c.FailureLog == nil {
		return refusal("registry")
	}
	if err := validateRuntime(c.Runtime); err != nil {
		return err
	}
	if c.MaximumWait < 0 || c.MaximumWait > 600*time.Second {
		return refusal("input")
	}
	return nil
}

func validateRuntime(r Runtime) error {
	if r.Now == nil || r.Nonce == nil || r.Ticker == nil {
		return refusal("registry")
	}
	return nil
}

// WriteTimeout gives the composition root the ceiling derived from the registry.
func (s *Server) WriteTimeout() time.Duration {
	maximum := s.config.MaximumWait
	for _, tool := range s.config.Registry.entries {
		maximum = max(maximum, tool.meta.Deadline)
	}
	return maximum + time.Minute
}
