package sshserver

import (
	"context"
	"errors"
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
				_ = preauth.SendAuthBanner(reasonTemporary + ". " + remedyRetry + "\n")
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

// refusalLogLimit bounds memory even when every attempt offers a different key.
const refusalLogLimit = 1024

// logRefusal is shared by authentication and repository-scope refusals. Entries
// expire lazily; a full table suppresses new keys rather than evicting live ones
// and allowing a fingerprint to log again inside its one-minute window.
func (s *Server) logRefusal(ctx context.Context, caller peer, reason, repository string) {
	fingerprint := ssh.FingerprintSHA256(caller.key)
	s.refusalMu.Lock()
	defer s.refusalMu.Unlock()
	now := s.config.Now()
	for key, until := range s.refusals {
		if !now.Before(until) {
			delete(s.refusals, key)
		}
	}
	if _, exists := s.refusals[fingerprint]; exists || len(s.refusals) >= refusalLogLimit {
		return
	}
	if s.refusals == nil {
		s.refusals = make(map[string]time.Time)
	}
	s.refusals[fingerprint] = now.Add(time.Minute)
	logger := s.config.Logger
	if logger == nil {
		logger = slog.Default()
	}
	logger = logger.With("reason", reason, "fingerprint", fingerprint,
		"key_type", caller.key.Type(), "remote", caller.remote.String())
	if repository != "" {
		logger = logger.With("repository", repository)
	}
	logger.WarnContext(ctx, "SSH public key refused")
}
