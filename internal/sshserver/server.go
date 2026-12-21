package sshserver

import (
	"context"
	"io"
	"log/slog"
	"net"
	"sync"
	"time"

	"github.com/oberthci/oberth/internal/gitport"
	"golang.org/x/crypto/ssh"
)

type Identity struct {
	Actor, Fingerprint string
	CanAccess          func(string) bool
}
type Session struct {
	Identity            Identity
	Command             Command
	Input               io.ReadCloser
	Output, Diagnostics io.Writer
	Begin, End          func()
}

type AgentLease struct {
	Admit func(context.Context, Command) (context.Context, error)
	End   func()
}

type Config struct {
	Signer ssh.Signer
	// Logger receives bounded public-key refusal diagnostics; nil uses slog.Default.
	Logger    *slog.Logger
	Lookup    func(context.Context, ssh.PublicKey) (Identity, error)
	Run       func(context.Context, Session) error
	BookLease func(context.Context, Identity, gitport.AgentLeaseRequest) (AgentLease, error)
	// Refused records authenticated scope denials before Run can own the request.
	Refused                func(context.Context, Session, error) error
	Now                    func() time.Time
	Handshake, Idle, Total time.Duration
	Connections            int
	UnauthenticatedPerPeer int
}
type Server struct {
	config              Config
	slots               chan struct{}
	peerMu              sync.Mutex
	unauthenticated     map[string]int
	refusalMu           sync.Mutex
	refusals            map[string]time.Time
	refusalSuppressed   uint64
	refusalSummaryAfter time.Time
}

func New(c Config) (*Server, error) {

	if c.Signer == nil || c.Lookup == nil || c.Run == nil || c.Now == nil {
		return nil, failure(reasonConfig)
	}
	if c.Handshake <= 0 {
		c.Handshake = 5 * time.Second
	}
	if c.Idle <= 0 {
		c.Idle = 30 * time.Second
	}
	if c.Total <= 0 {
		c.Total = 30 * time.Minute
	}
	if c.Connections <= 0 {
		c.Connections = 64
	}
	if c.Connections < 2 {
		return nil, failure(reasonConfig)
	}
	if c.UnauthenticatedPerPeer <= 0 || c.UnauthenticatedPerPeer > c.Connections/2 {
		c.UnauthenticatedPerPeer = c.Connections / 2
	}
	return &Server{config: c, slots: make(chan struct{}, c.Connections), unauthenticated: make(map[string]int)}, nil
}
func (s *Server) Serve(ctx context.Context, listener net.Listener) error {
	ctx, cancel := context.WithCancel(ctx)
	var workers sync.WaitGroup
	stop := context.AfterFunc(ctx, func() { _ = listener.Close() })
	defer func() { cancel(); _ = listener.Close(); workers.Wait(); stop() }()
	for {
		conn, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return context.Cause(ctx)
			}
			return err
		}
		workers.Add(1)
		go func() { defer workers.Done(); _ = s.Handle(ctx, conn) }()
	}
}

// Handle is also usable with an in-memory net.Pipe for transport contracts.
func (s *Server) Handle(ctx context.Context, conn net.Conn) error {
	release, ok := s.takeHandshake(conn.RemoteAddr())
	if !ok {
		_ = conn.Close()
		return failure(reasonIdentity)
	}
	select {
	case s.slots <- struct{}{}:
	default:
		release()
		_ = conn.Close()
		return failure(reasonIdentity)
	}
	defer func() { <-s.slots }()
	return s.handle(ctx, conn, release)
}

func (s *Server) handle(ctx context.Context, conn net.Conn, release func()) error {
	defer release()
	defer func() { _ = conn.Close() }()
	ctx, cancel := context.WithTimeout(ctx, s.config.Total)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	caller := peer{remote: conn.RemoteAddr(), abort: func() { _ = conn.Close() }}
	native := s.handshakeConfig(ctx, conn, &caller)
	if err := conn.SetDeadline(s.config.Now().Add(s.config.Handshake)); err != nil {
		return err
	}
	session, channels, requests, err := ssh.NewServerConn(conn, native)
	if err != nil {
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		return failure(reasonIdentity)
	}
	release()
	defer func() { _ = session.Close() }()
	deadline, _ := ctx.Deadline()
	if err = conn.SetDeadline(deadline); err != nil {
		return err
	}
	waiting := time.AfterFunc(s.config.Idle, func() { _ = conn.Close() })
	defer waiting.Stop()
	done := make(chan struct{})
	go func() { ssh.DiscardRequests(requests); cancel(); close(done) }()
	defer func() { _ = session.Close(); <-done }()
	for channel := range channels {
		if channel.ChannelType() != "session" && (channel.ChannelType() != gitport.AgentLeaseChannel || s.config.BookLease == nil) {
			_ = channel.Reject(ssh.UnknownChannelType, reasonCommand)
			continue
		}
		waiting.Stop()
		stream, reqs, err := channel.Accept()
		if err != nil {
			return err
		}
		lease, err := s.bookLease(ctx, caller.identity, channel)
		s.session(ctx, pendingGitSession{caller: caller, stream: stream, requests: reqs, lease: lease, bookingErr: err})
		waiting.Reset(s.config.Idle)
	}
	return nil
}

func (s *Server) bookLease(ctx context.Context, identity Identity, channel ssh.NewChannel) (AgentLease, error) {
	if s.config.BookLease == nil {
		return AgentLease{}, nil
	}
	data := channel.ExtraData()
	var booking gitport.AgentLeaseRequest
	if channel.ChannelType() != gitport.AgentLeaseChannel || len(data) > 160 || ssh.Unmarshal(data, &booking) != nil {
		return AgentLease{}, leaseRequired{}
	}
	return s.config.BookLease(ctx, identity, booking)
}

type leaseRequired struct{}

func (leaseRequired) Error() string       { return gitport.AgentLeaseRequired }
func (leaseRequired) GitFeedback() string { return gitport.AgentLeaseRequired }

type peer struct {
	key      ssh.PublicKey
	remote   net.Addr
	identity Identity
	abort    func()
}

type pendingGitSession struct {
	caller     peer
	stream     ssh.Channel
	requests   <-chan *ssh.Request
	lease      AgentLease
	bookingErr error
}

func (s *Server) session(ctx context.Context, pending pendingGitSession) {
	defer func() { _ = pending.stream.Close() }()
	if pending.lease.End != nil {
		end := sync.OnceFunc(pending.lease.End)
		stop := context.AfterFunc(ctx, end)
		defer func() { stop(); end() }()
	}
	waiting := time.AfterFunc(s.config.Idle, pending.caller.abort)
	defer waiting.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case request, ok := <-pending.requests:
			if !ok {
				return
			}
			if request.Type != "exec" {
				_ = request.Reply(false, nil)
				continue
			}
			s.execRequest(ctx, pending, request, waiting)
			return
		}
	}
}

func (s *Server) execRequest(ctx context.Context, pending pendingGitSession, request *ssh.Request, waiting *time.Timer) {
	var payload struct{ Command string }
	if ssh.Unmarshal(request.Payload, &payload) != nil {
		_ = request.Reply(false, nil)
		return
	}
	cmd, err := ParseCommand(payload.Command)
	if err == nil && !pending.caller.identity.CanAccess(cmd.Repository) {
		s.logRefusal(ctx, pending.caller, "out of scope", cmd.Repository)
		err = s.refuseScope(ctx, pending.caller.identity, cmd)
	}
	if err != nil {
		_, _ = io.WriteString(pending.stream.Stderr(), gitFailure(err)+"\n")
		_ = request.Reply(false, nil)
		return
	}
	_ = request.Reply(true, nil)
	waiting.Stop()
	err = pending.bookingErr
	if err == nil && pending.lease.Admit != nil {
		ctx, err = pending.lease.Admit(ctx, cmd)
	}
	if err != nil {
		writeGitExit(pending.stream, err)
		return
	}
	s.execute(ctx, pending.caller, cmd, pending.stream)
}
func (s *Server) execute(ctx context.Context, caller peer, cmd Command, ch ssh.Channel) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	idle := newIdle(ch, s.config.Idle, func() { cancel(); caller.abort() }, s.config.Now)
	defer idle.close()
	err := s.config.Run(ctx, Session{Identity: caller.identity, Command: cmd, Input: idle, Output: idle, Diagnostics: idle.stderr(), Begin: idle.begin, End: idle.end})
	writeGitExit(ch, err)
}

func writeGitExit(ch ssh.Channel, err error) {
	code := uint32(0)
	if err != nil {
		code = 1
		if text := gitFailure(err); text != "" {
			_, _ = io.WriteString(ch.Stderr(), text+"\n")
		}

	}
	_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{code}))
}
