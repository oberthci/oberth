package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io/fs"
	"path/filepath"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/clientcert"
	"github.com/oberthci/oberth/internal/publicerr"
)

type readIdentity struct {
	digest, authority          [32]byte
	profile, owner             string
	subject                    []byte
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

func (s *flowSession) prepareRead(log bool) error {
	if err := s.connect(); err != nil {
		return err
	}
	if s.readIdentity == nil {
		return s.rememberReadIdentity(log)
	}
	return nil
}

// Repeat only the caller's read, before its cursor advances. Administrator
// credentials change only after refusal; bearer and uplink logs renew once.
func (s *flowSession) read(ctx context.Context, invoke func(context.Context) error, log bool) error {
	if err := s.prepareRead(log); err != nil {
		return err
	}
	identity := s.readIdentity
	if identity == nil || !log && !identity.administrator {
		return invoke(ctx)
	}
	if !identity.administrator {
		return s.readLog(ctx, invoke)
	}
	err := invoke(ctx)
	if ctx.Err() != nil || !readAuthenticationFailed(err) {
		return err
	}
	changed, reloadErr := s.reloadReadIdentity()
	if reloadErr != nil {
		return reloadErr
	}
	if !changed {
		return err
	}
	return invoke(ctx)
}

func (s *flowSession) readLog(ctx context.Context, invoke func(context.Context) error) error {
	data, err := logCertificate(s.resolved.ClientCert)
	if err != nil || sha256.Sum256(data) != s.readIdentity.digest {
		return s.reconnectLogOnce(ctx, invoke, err)
	}
	err = invoke(ctx)
	if ctx.Err() == nil && readAuthenticationFailed(err) {
		return s.reconnectLogOnce(ctx, invoke, err)
	}
	return err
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
	s.remote, s.resolved, identity.digest = remote, resolved, digest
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
		if !apicontract.SameServerAddress(p.ServerURL, resolved.URL) || identity.administrator && (p.Uplink || p.Identity != identity.owner) {
			return client.Options{}, readIdentityFailure(nil)
		}
		env := func(name string) string {
			if name == "OBERTH_PROFILE" {
				return identity.profile
			}
			return s.app.env(name)
		}
		options := s.options.transport
		options.URL, options.CAFile = resolved.URL, resolved.CAFile
		current, err := client.Resolve(options, s.app.base, env)
		if err != nil {
			return client.Options{}, err
		}
		if current.CAFile != resolved.CAFile {
			return client.Options{}, readIdentityFailure(nil)
		}
		resolved.ClientCert, resolved.ClientKey = current.ClientCert, current.ClientKey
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
