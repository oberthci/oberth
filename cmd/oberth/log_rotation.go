package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io/fs"
	"path/filepath"
	"time"

	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/clientcert"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/restartretry"
)

// A previously accepted administrator may bridge the installer's profile swap.
// First-call refusals, uplinks, bearer credentials and mutations never enter it.
const certificateSwapGrace = 5 * time.Second

type readIdentity struct {
	digest, loaded, authority  [32]byte
	profile, owner             string
	subject                    []byte
	accepted, log              bool
	administrator, reconnected bool
}

func (s *flowSession) invokeLog(name string, args, out any) error {
	return s.invokeCall(name, args, out, true)
}

// Preserve wire refusals for explicit commands, including JSON output.
func (s *flowSession) callRead(ctx context.Context, call remoteCall) (json.RawMessage, bool, error) {
	var data json.RawMessage
	var refused bool
	err := s.read(ctx, func(ctx context.Context) error {
		var err error
		data, refused, err = callRemote(ctx, s.remote, call)
		if refused && err == nil {
			var problem struct {
				Code           publicerr.Code
				Reason, Remedy string
			}
			if json.Unmarshal(data, &problem) == nil {
				p := publicerr.New(problem.Code, problem.Reason, problem.Remedy, nil)
				if logAuthenticationFailed(p) {
					return p
				}
			}
		}
		return err
	}, false)
	if refused && logAuthenticationFailed(err) {
		err = nil
	}
	return data, refused, err
}

// Only the read supplied by the caller may repeat; its cursor advances outside
// this boundary, after an accepted reply. The grace bounds refused credentials;
// an accepted long poll retains the caller's original response deadline.
func (s *flowSession) prepareRead(log bool) error {
	if err := s.connect(); err != nil {
		return err
	}
	if s.readIdentity == nil {
		if err := s.rememberReadIdentity(log); err != nil {
			return err
		}
	}
	identity := s.readIdentity
	if identity != nil && (identity.accepted || log) {
		data, err := logCertificate(s.resolved.ClientCert)
		if err != nil || sha256.Sum256(data) != identity.digest {
			_, err = s.reloadReadIdentity()
			return err
		}
	}
	return nil
}

func (s *flowSession) read(ctx context.Context, invoke func(context.Context) error, log bool) error {
	err := s.prepareRead(log)
	if err == nil {
		err = invoke(ctx)
	}
	identity := s.readIdentity
	if err == nil {
		if identity != nil {
			identity.accepted, identity.digest = true, identity.loaded
		}
		return nil
	}
	if identity == nil || !readAuthenticationFailed(err) || ctx.Err() != nil {
		return err
	}
	if identity.administrator && !identity.accepted {
		return err
	}
	return s.reconnectRead(ctx, invoke, err)
}

func (s *flowSession) reconnectRead(ctx context.Context, invoke func(context.Context) error, original error) error {
	if !s.readIdentity.administrator {
		return s.reconnectLogOnce(ctx, invoke, original)
	}
	err := s.reconnectReadUntil(ctx, invoke, original)
	if err != nil && s.readIdentity.log && s.readIdentity.loaded != s.readIdentity.digest {
		return readIdentityFailure(err)
	}
	return err
}

func (s *flowSession) reconnectReadUntil(ctx context.Context, invoke func(context.Context) error, original error) error {
	started := s.app.config.Time()
	notice := restartretry.NewNotice(2*time.Second, s.app.diagnostic, client.ReconnectNotice)
	defer notice.Stop()
	for {
		left := certificateSwapGrace - s.app.config.Time().Sub(started)
		if left <= 0 {
			return original
		}
		if err := s.app.config.WaitFor(ctx, min(time.Second, left)); err != nil {
			return err
		}
		if err := showReadNotice(s.app.config.Time().Sub(started), notice); err != nil {
			return err
		}
		changed, err := s.reloadReadIdentity()
		if err == nil && changed {
			err = invoke(ctx)
		}
		if err == nil && changed {
			s.readIdentity.digest = s.readIdentity.loaded
			return nil
		}
		if err != nil && !readAuthenticationFailed(err) {
			return err
		}
	}
}

func showReadNotice(elapsed time.Duration, notice *restartretry.Notice) error {
	if elapsed >= 2*time.Second {
		return notice.Show()
	}
	return nil
}

// Preserve the existing one-shot log renewal for bearer and uplink readers.
func (s *flowSession) reconnectLogOnce(ctx context.Context, invoke func(context.Context) error, original error) error {
	if s.readIdentity.reconnected {
		return readIdentityFailure(original)
	}
	s.readIdentity.reconnected = true
	_, err := s.reloadReadIdentity()
	if err == nil {
		err = invoke(ctx)
	}
	if err != nil {
		if publicerr.Classify(err).Code() == publicerr.Forbidden && !logAuthenticationFailed(err) {
			return err
		}
		return readIdentityFailure(err)
	}
	return nil
}

func (s *flowSession) rememberReadIdentity(log bool) error {
	profile := ""
	dir := filepath.Dir(s.resolved.ClientCert)
	if s.resolved.ClientCert != "" && filepath.Dir(dir) == s.app.base {
		profile = filepath.Base(dir)
	}
	if !log && (profile == "" || s.resolved.TokenFile != "") {
		return nil
	}
	identity, err := s.savedReadIdentity(profile)
	if err != nil {
		return err
	}
	if log || identity.administrator {
		identity.log = log
		s.readIdentity = identity
	}
	return nil
}

func (s *flowSession) savedReadIdentity(profile string) (*readIdentity, error) {
	identity := &readIdentity{profile: profile}
	ca, err := logCertificate(s.resolved.CAFile)
	if err != nil {
		return nil, err
	}
	data, err := logCertificate(s.resolved.ClientCert)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if len(data) > 0 {
		leaf, err := clientcert.ParseCertificate(data)
		if err != nil {
			return nil, err
		}
		identity.subject = leaf.RawSubject
		identity.administrator = profile != "" && s.resolved.TokenFile == "" && leaf.Subject.CommonName == "admin"
	}
	if identity.administrator {
		p, _, err := client.SelectedProfile(s.app.base, profile)
		if err != nil {
			return nil, err
		}
		identity.administrator = !p.Uplink
		identity.owner = p.Identity
	}
	identity.digest, identity.authority = sha256.Sum256(data), sha256.Sum256(ca)
	identity.loaded = identity.digest
	return identity, nil
}

func logCertificate(path string) ([]byte, error) {
	if path == "" {
		return nil, nil
	}
	return client.ReadPublic(path)
}

func logAuthenticationFailed(err error) bool {
	if err == nil {
		return false
	}
	p := publicerr.Classify(err)
	return p.Code() == publicerr.Forbidden && p.Reason() == "Caller credentials are invalid." || p.Reason() == "Server refused this client certificate."
}

func readAuthenticationFailed(err error) bool {
	return logAuthenticationFailed(err) || errors.Is(err, fs.ErrNotExist)
}

func (s *flowSession) reloadReadIdentity() (bool, error) {
	identity := s.readIdentity
	resolved, err := s.readProfileCredentials()
	if err != nil {
		return false, err
	}
	data, err := logCertificate(resolved.ClientCert)
	if err != nil {
		return false, err
	}
	if identity.administrator {
		leaf, err := clientcert.ParseCertificate(data)
		if err != nil || !bytes.Equal(leaf.RawSubject, identity.subject) {
			return false, readIdentityFailure(err)
		}
	}
	digest := sha256.Sum256(data)
	if digest == identity.digest && identity.administrator {
		return false, nil
	}
	cfg := s.app.config
	cfg.Options, cfg.Diagnostic = resolved, s.app.diagnostic
	remote, err := client.New(cfg)
	if err != nil {
		return false, err
	}
	s.close()
	s.remote, s.resolved, identity.loaded = remote, resolved, digest
	return true, nil
}

func (s *flowSession) readProfileCredentials() (client.Options, error) {
	identity := s.readIdentity
	resolved := s.resolved
	if identity.profile != "" {
		p, _, err := client.SelectedProfile(s.app.base, identity.profile)
		if err != nil {
			return client.Options{}, err
		}
		// Reload only the selected installation's credentials, preserving endpoint and trust.
		if p.ServerURL != resolved.URL || p.CAFile != resolved.CAFile || identity.administrator && (p.Uplink || p.Identity != identity.owner) {
			return client.Options{}, readIdentityFailure(nil)
		}
		resolved.ClientCert, resolved.ClientKey = p.AdminCert, p.AdminKey
	}
	ca, err := logCertificate(resolved.CAFile)
	if err != nil {
		return client.Options{}, err
	}
	if sha256.Sum256(ca) != identity.authority {
		return client.Options{}, readIdentityFailure(nil)
	}
	return resolved, nil
}

func readIdentityFailure(cause error) error {
	return publicerr.New(publicerr.Unavailable, "Log connection could not be renewed.", "Re-run the command.", cause)
}
