package main

import (
	"bytes"
	"context"
	"maps"
	"slices"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/installer"
	"github.com/oberthci/oberth/internal/secretstore"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
)

type portableGrant struct {
	Scope apicontract.SecretScope
	State string
}

type portableGrants map[apicontract.SecretPutArgs]portableGrant

func portableGrantProblem() error {
	return installationProblem("Workflow secret scope is incomplete.", "Check approved paths and account presence with access list or choose --only issues.")
}

// Only an administrator receives account presence. Recompute the named
// principals using the same rules as a write and identify the effective tier.
func portableGrantScope(q apicontract.SecretPutArgs, g apicontract.Grant) (portableGrant, error) {
	names := make([]string, len(g.Presence))
	state := ""
	for i, check := range g.Presence {
		names[i] = check.Name
		if i == 0 {
			state = check.State
		}
		if state != check.State {
			state = "unknown"
		}
	}
	for _, tier := range []string{"ci", "release"} {
		scope := apicontract.SecretScope{Tier: tier, DefaultBranchOnly: g.DefaultBranchOnly}
		accounts, err := service.SecretAccounts(q, scope)
		if err == nil && slices.Equal(accounts, names) {
			return portableGrant{scope, state}, nil
		}
	}
	return portableGrant{}, portableGrantProblem()
}

func livePortableGrants(ctx context.Context, remote *client.Client) (portableGrants, error) {
	var page apicontract.GrantPage
	args := apicontract.AccessListArgs{Kind: string(stateport.GrantStorePath)}
	if err := remote.Invoke(ctx, "access_list", args, &page); err != nil {
		return nil, err
	}
	if page.Grants == nil {
		return nil, portableGrantProblem()
	}
	out := portableGrants{}
	for _, g := range page.Grants {
		q := apicontract.SecretPutArgs{Repo: g.Repo, Workflow: g.File, Step: g.Step, Secret: g.Path}
		if _, ok := out[q]; ok || g.Status != "approved" {
			return nil, portableGrantProblem()
		}
		grant, err := portableGrantScope(q, g)
		if err != nil {
			return nil, err
		}
		out[q] = grant
	}
	return out, nil
}

func (p *portableOperation) captureSecrets(ctx context.Context, s installationSession, remote *client.Client) error {
	grants, err := livePortableGrants(ctx, remote)
	if err != nil {
		return err
	}
	p.archive.header.Secrets = len(grants)
	for _, grant := range grants {
		if grant.State != "present" {
			p.result.Unavailable++
		}
	}
	if p.request.enabled("dry-run") || len(grants) == 0 {
		return nil
	}
	if p.result.Unavailable != 0 {
		return portableGrantProblem()
	}
	if err = s.readPortableValues(ctx, func(reader secretstore.ExportReader) error {
		return p.archive.readValues(ctx, reader, grants)
	}); err != nil {
		return err
	}
	latest, err := livePortableGrants(ctx, remote)
	if err != nil {
		return err
	}
	if !maps.Equal(grants, latest) {
		return portableGrantProblem()
	}
	return nil
}

func (s installationSession) readPortableValues(ctx context.Context, read func(secretstore.ExportReader) error) error {
	raw, err := client.ReadPrivate(s.request.text("store-token-file"))
	defer clear(raw)
	token := bytes.TrimSpace(raw)
	if err != nil || len(token) == 0 || bytes.ContainsAny(token, "\r\n\x00") {
		return installationProblem("Workflow values need read access.", "Pass --store-token-file with a private short-lived read token or choose --only issues.")
	}
	if s.request.text("config") != "" {
		store, cfg, err := openCommandStore(s.request)
		if err != nil {
			return err
		}
		defer store.Close()
		return read(secretstore.ExportReader{Client: store, Mount: cfg.Mount, Token: token})
	}
	if err = s.openEngine(); err != nil {
		return err
	}
	defer s.engine.Credentials.Close()
	return s.engine.WithExportReader(ctx, token, read)
}

func (a *portableArchive) readValues(ctx context.Context, reader secretstore.ExportReader, grants portableGrants) error {
	for target, g := range grants {
		secret := portableSecret{Target: target, Scope: g.Scope}
		value, err := secret.readValue(ctx, reader)
		if err != nil {
			return err
		}
		secret.Value = value
		a.secrets = append(a.secrets, secret)
		a.size += len(value)
		if a.size > installer.PortableBytes {
			return portableSize()
		}
	}
	// A rotation can change bytes without changing a grant or its presence.
	for _, secret := range a.secrets {
		latest, err := secret.readValue(ctx, reader)
		same := bytes.Equal(latest, secret.Value)
		clear(latest)
		if err != nil || !same {
			return portableValueProblem()
		}
	}
	return nil
}

func portableValueProblem() error {
	return installationProblem("Cannot verify workflow secret values.", "Pause rotations and check read access and matching values on every approved account.")
}

func (s portableSecret) readValue(ctx context.Context, reader secretstore.ExportReader) ([]byte, error) {
	accounts, err := service.SecretAccounts(s.Target, s.Scope)
	if err != nil {
		return nil, portableGrantProblem()
	}
	var value []byte
	for i, account := range accounts {
		next, err := reader.Read(ctx, account, s.Target.Secret)
		if err != nil || i > 0 && !bytes.Equal(next, value) {
			clear(value)
			clear(next)
			return nil, portableValueProblem()
		}
		if i == 0 {
			value = next
		} else {
			clear(next)
		}
	}
	return value, nil
}

func (a *portableArchive) checkSecretTarget(ctx context.Context, remote *client.Client) error {
	if len(a.secrets) == 0 {
		return nil
	}
	grants, err := livePortableGrants(ctx, remote)
	if err != nil {
		return err
	}
	for _, v := range a.secrets {
		g, ok := grants[v.Target]
		if !ok || g.Scope != v.Scope || g.State != "missing" {
			return installationProblem("Secret target is occupied or unmatched.", "Approve matching grants on an empty isolated destination or choose --only issues.")
		}
	}
	return nil
}
