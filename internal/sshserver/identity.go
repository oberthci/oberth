package sshserver

import (
	"context"
	"errors"
	"github.com/oberthci/oberth/internal/publicerr"
	"log/slog"
	"net"
	"time"

	"golang.org/x/crypto/ssh"
)

// UnregisteredError is a completed identity lookup that found no usable key.
// Other lookup errors are temporary failures and never become ordinary denial.
type UnregisteredError struct {
	// Revoked distinguishes a known revoked identity from an unknown key.
	Revoked bool
}

func (*UnregisteredError) Error() string { return reasonUnregistered + ". " + remedyRegister }
func (s *Server) handshakeConfig(ctx context.Context, conn net.Conn, caller *peer) *ssh.ServerConfig {
	var preauth ssh.ServerPreAuthConn
	lookup := func(key ssh.PublicKey) (*ssh.Permissions, error) {
		value, err := s.lookup(ctx, key)
		var missing *UnregisteredError
		if errors.As(err, &missing) {
			reason := "unregistered"
			if missing.Revoked {
				reason = "revoked"
			}
			s.logRefusal(ctx, peer{key: key, remote: conn.RemoteAddr()}, reason, "")
			if preauth != nil {
				_ = preauth.SendAuthBanner(missing.Error() + "\n")
			}
		}
		if err != nil && !errors.As(err, &missing) {
			if preauth != nil {
				p := publicerr.Dependency("Git identity lookup", err)
				message := p.Reason() + ". " + p.Remedy()
				if p.Retryable() {
					message = reasonTemporary + ". " + remedyRetry
				}
				_ = preauth.SendAuthBanner(message + "\n")
			}
			_ = conn.Close()
		}
		if err == nil {
			caller.identity, caller.key = value, key
		}
		return nil, err
	}
	cfg := &ssh.ServerConfig{PreAuthConnCallback: func(c ssh.ServerPreAuthConn) { preauth = c },
		PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) { return lookup(key) },
		VerifiedPublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey, _ *ssh.Permissions, _ string) (*ssh.Permissions, error) {
			return lookup(key)
		}}
	cfg.AddHostKey(s.config.Signer)
	return cfg
}
func (s *Server) lookup(ctx context.Context, key ssh.PublicKey) (Identity, error) {
	phase, cancel := context.WithTimeout(ctx, s.config.Handshake)
	defer cancel()
	value, err := s.config.Lookup(phase, key)
	if err != nil {
		return Identity{}, err
	}
	if value.Actor == "" || value.CanAccess == nil {
		return Identity{}, &UnregisteredError{}
	}
	return value, nil
}

// refusalLogLimit caps unregistered entries; registered keys may exceed it.
const refusalLogLimit = 1024

// logRefusal is shared by authentication and repository-scope refusals. Entries
// expire lazily; log writers run without holding the rate-limit mutex.
func (s *Server) logRefusal(ctx context.Context, caller peer, reason, repository string) {
	fingerprint := ssh.FingerprintSHA256(caller.key)
	allowed, suppressed := s.takeRefusalLog(fingerprint, reason)
	logger := s.config.Logger
	if logger == nil {
		logger = slog.Default()
	}
	if suppressed > 0 {
		logger.WarnContext(ctx, "SSH refusal logs suppressed", "reason", "unregistered table full", "count", suppressed)
	}
	if !allowed {
		return
	}
	logger = logger.With("reason", reason, "fingerprint", fingerprint,
		"key_type", caller.key.Type(), "remote", caller.remote.String())
	if repository != "" {
		logger = logger.With("repository", repository)
	}
	logger.WarnContext(ctx, "SSH public key refused")
}

// takeRefusalLog reserves a line or counts a capacity-suppressed attempt. The
// first suppression emits a summary; subsequent summaries include all attempts
// since the preceding summary and wait at least a minute for another refusal.
func (s *Server) takeRefusalLog(fingerprint, reason string) (bool, uint64) {
	s.refusalMu.Lock()
	defer s.refusalMu.Unlock()
	now := s.config.Now()
	if len(s.refusals) >= refusalLogLimit {
		for key, until := range s.refusals {
			if !now.Before(until) {
				delete(s.refusals, key)
			}
		}
	}
	if until, exists := s.refusals[fingerprint]; exists && now.Before(until) {
		return false, 0
	}
	if len(s.refusals) >= refusalLogLimit && reason == "unregistered" {
		s.refusalSuppressed++
		if now.Before(s.refusalSummaryAfter) {
			return false, 0
		}
		count := s.refusalSuppressed
		s.refusalSuppressed = 0
		s.refusalSummaryAfter = now.Add(time.Minute)
		return false, count
	}
	if s.refusals == nil {
		s.refusals = make(map[string]time.Time)
	}
	s.refusals[fingerprint] = now.Add(time.Minute)
	return true, 0
}
