package main

import (
	"context"
	"crypto/rand"
	"fmt"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/sshserver"
	"github.com/oberthci/oberth/internal/stateport"
)

func (o *serverOwners) bookGitLease(ctx context.Context, identity sshserver.Identity, request gitport.AgentLeaseRequest) (sshserver.AgentLease, error) {
	label := model.IssueSession{Agent: request.Agent, Host: request.Host}
	if !label.Valid() {
		return sshserver.AgentLease{}, publicerr.New(publicerr.InvalidInput, "Invalid Git agent label.", "Check OBERTH_AGENT and run the Git command again.", nil)
	}
	who, err := (currentAuthority{o}).byFingerprint(ctx, identity.Fingerprint, "ssh")
	if err != nil {
		return sshserver.AgentLease{}, err
	}
	now := o.c.clock.Now()
	lease := stateport.AgentLease{
		ID: rand.Text(), Key: rand.Text(), TokenDigest: apicontract.SecretDigest(rand.Text()),
		Credential: identity.Fingerprint, Scope: who.Scope, Label: label.ForActor(who.Identity),
		Source: "git", Vendor: model.LeaseVendor(request.Vendor), Started: now,
		Action: model.AgentAction{Operation: "git", At: now},
	}
	booked, err := o.c.store.BookAgentLease(ctx, lease.Key, lease, "")
	if err == nil && !booked {
		return sshserver.AgentLease{}, publicerr.New(publicerr.Unavailable, fmt.Sprintf("Git lease limit reached (%d per uplink).", stateport.AgentLeaseUplinkLimit), "Wait for a Git command to end, then run it again.", nil)
	}
	if err != nil {
		return sshserver.AgentLease{}, publicerr.New(publicerr.Unavailable, "Git lease unavailable.", "Run the Git command again when the server is ready.", nil)
	}
	return sshserver.AgentLease{
		Admit: func(ctx context.Context, command sshserver.Command) (context.Context, error) {
			return o.admitGitLease(ctx, lease, command)
		},
		End: func() {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
			defer cancel()
			_, _ = o.c.store.EndAgentLease(cleanup, lease)
		},
	}, nil
}

func (o *serverOwners) admitGitLease(ctx context.Context, lease stateport.AgentLease, command sshserver.Command) (context.Context, error) {
	operation := "git fetch"
	if command.Service == "git-receive-pack" {
		operation = "git push"
	}
	lease.KeepUntil, _ = ctx.Deadline()
	if err := o.c.store.RenewAgentLease(ctx, lease, model.AgentAction{Operation: operation, At: o.c.clock.Now()}); err != nil {
		return ctx, publicerr.New(publicerr.Forbidden, "Git lease ended before transfer.", "Run the Git command again.", nil)
	}
	return stateport.WithAgentLease(ctx, lease.Label.Owner, model.AgentLeaseAttribution{ID: lease.ID, Agent: lease.Label.Agent, Host: lease.Label.Host}), nil
}
