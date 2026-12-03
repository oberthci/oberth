package main

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"golang.org/x/crypto/ssh"
)

func (a serverAdministration) PersistKey(ctx context.Context, q apicontract.UpstreamProvideKeyArgs) (apicontract.UpstreamKeyResult, error) {
	a.owner.keyMu.Lock()
	defer a.owner.keyMu.Unlock()
	var out apicontract.UpstreamKeyResult
	u, err := a.owner.c.store.Upstream(ctx, q.Name)
	if err != nil {
		return out, err
	}
	raw := []byte(q.PrivateKey)
	defer clear(raw)
	signer, err := ssh.ParsePrivateKey(raw)
	if err != nil {
		return out, publicerr.New(publicerr.InvalidInput, "Private key is invalid.", "Provide a valid unencrypted SSH private key.", nil)
	}
	out.PublicKey = string(ssh.MarshalAuthorizedKey(signer.PublicKey()))
	out.Fingerprint = ssh.FingerprintSHA256(signer.PublicKey())
	names, scope, err := a.upstreamKeyScope(ctx, u, q, out.PublicKey)
	if err != nil {
		return apicontract.UpstreamKeyResult{}, err
	}
	if err = ctx.Err(); err != nil {
		return apicontract.UpstreamKeyResult{}, err
	}
	dir := a.identityDirectory(u.KeyName)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return apicontract.UpstreamKeyResult{}, err
	}
	if err = writeServerState(filepath.Join(dir, "id_ed25519"), raw); err != nil {
		return apicontract.UpstreamKeyResult{}, err
	}
	out.Scope = scope
	for i, name := range names {
		out.Upstreams = append(out.Upstreams, a.probeImportedKey(ctx, name, len(names)-i))
	}
	return out, nil
}

func (a serverAdministration) probeImportedKey(ctx context.Context, name string, remaining int) apicontract.Upstream {
	remedy := "Probe this upstream again to verify the imported key."
	if ctx.Err() != nil {
		return apicontract.Upstream{Name: name, Pending: new(true), DisplayReason: "Upstream was not checked.", Remedy: remedy}
	}
	budget := 15 * time.Second
	if deadline, ok := ctx.Deadline(); ok {
		// Reserve a share for the reply as well as each remaining upstream.
		budget = min(budget, deadline.Sub(a.owner.c.clock.Now())/time.Duration(remaining+1))
	}
	probeCtx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	probe, err := a.ProbeUpstream(probeCtx, name, "")
	if probeCtx.Err() != nil {
		probe.Name, probe.Pending = name, new(true)
		probe.DisplayReason, probe.Remedy, probe.Context = "Upstream probe timed out.", remedy, nil
		if probeCtx.Err() == context.Canceled {
			probe.DisplayReason = "Upstream probe canceled."
		}
	} else if err != nil {
		problem := publicerr.Classify(err)
		probe.Name, probe.Pending = name, new(true)
		reason := upstreamProbeStatusReason(err)
		probe.DisplayReason = reason
		probe.Context, probe.Remedy = problem.Context, problem.Remedy()
	}
	return probe
}

func (a serverAdministration) upstreamKeyScope(ctx context.Context, u stateport.Upstream, q apicontract.UpstreamProvideKeyArgs, public string) ([]string, string, error) {
	if !upstreamKeyScopeMatches(u.KeyName, q) {
		return nil, "", publicerr.New(publicerr.InvalidInput, "Identity scope does not match.", "Use --shared for a shared identity; --dedicated-key requires an upstream registered with a dedicated key.", nil)
	}
	if u.KeyName != "shared" {
		return []string{u.Name}, "dedicated identity for " + u.Name, nil
	}
	rows, err := a.owner.c.store.UpstreamBindings(ctx)
	if err != nil {
		return nil, "", err
	}
	var names []string
	for _, row := range rows {
		if row.KeyName == u.KeyName {
			names = append(names, row.Name)
		}
	}
	change := "shared identity replaced; affects: "
	if len(names) > 1 && !q.Shared {
		identity, err := a.PublicIdentity(ctx, u.KeyName)
		if err != nil || identity.PublicKey != public {
			problem := publicerr.New(publicerr.Conflict, "Shared identity needs confirmation.", "Rerun with --shared to replace the key for all affected upstreams.", nil)
			problem.Context = []string{"Affected upstreams: " + strings.Join(names, ", ")}
			return nil, "", problem
		}
		change = "shared identity unchanged; affects: "
	}
	return names, change + strings.Join(names, ", "), nil
}

func upstreamKeyScopeMatches(keyName string, q apicontract.UpstreamProvideKeyArgs) bool {
	if q.Shared {
		return keyName == "shared" && !q.DedicatedKey
	}
	return !q.DedicatedKey || keyName != "shared"
}

func forgeKeyRefusal(repository, address, public string) error {
	key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(public))
	if err != nil {
		return err
	}
	endpoint, err := url.Parse(address)
	if err != nil {
		return err
	}
	remedy := "Add this public key on " + endpoint.Hostname() + ", then retry."
	if publicerr.CheckMessage(remedy, 120) != nil {
		remedy = "Add this public key on the forge named below, then retry."
	}
	problem := publicerr.New(publicerr.Unavailable, forgeKeyRefusedReason, remedy, nil)
	problem.Context = []string{"Repository: " + repository, "Forge: " + endpoint.Hostname(), "Forge refused Oberth's SSH key " + ssh.FingerprintSHA256(key)}
	return problem
}
