package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/secretstore"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/sourcedelivery"
	"github.com/oberthci/oberth/internal/sshserver"
	"golang.org/x/crypto/ssh"
	auth "k8s.io/api/authentication/v1"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func (o *serverOwners) sourcePart(ctx context.Context) (Part, error) {
	budgets, err := sourcedelivery.ResolveSettings(o.settings.SourceDelivery)
	if err != nil {
		return Part{}, err
	}
	server, err := sshserver.New(sshserver.Config{Signer: o.c.hostKey, Logger: slog.New(slog.NewTextHandler(o.c.diagnostic, nil)), Lookup: o.sshIdentity, BookLease: o.bookGitLease, Run: o.gitSession, Refused: o.refusedSession, Now: o.c.clock.Now})
	if err != nil {
		return Part{}, err
	}
	o.c.ssh = server.Serve
	authentication := sourcedelivery.KubernetesAuth{Review: func(ctx context.Context, r *auth.TokenReview) (*auth.TokenReview, error) {
		return o.cluster.Kube.AuthenticationV1().TokenReviews().Create(ctx, r, meta.CreateOptions{})
	}, Pod: func(ctx context.Context, ns, name string) (*core.Pod, error) {
		return o.cluster.Kube.CoreV1().Pods(ns).Get(ctx, name, meta.GetOptions{})
	}}
	source := sourcedelivery.New(sourcedelivery.Config{Authenticate: authentication.Authenticate, Run: o.sourceRun, Stage: o.cache.Stage, Overlay: o.assistSource, BeginDelivery: o.beginSourceDelivery, Now: o.c.clock.Now, Budgets: &budgets, Metric: o.sourceObservation, Permits: &o.c.health.source.permits, RecordFailure: func(ctx context.Context, caller sourcedelivery.Caller, started time.Time) error {
		return o.recordDelivery(ctx, caller, runlog.InfrastructureReceipt{Kind: "source", StartedAt: started})
	}, RecordSuccess: func(ctx context.Context, caller sourcedelivery.Caller, started time.Time, receipt sourcedelivery.LoadReceipt) error {
		return o.recordDelivery(ctx, caller, runlog.InfrastructureReceipt{Kind: "source", StartedAt: started, Delivered: true, AssistManifestKnown: receipt.Descriptor.Kind == sourcecontract.Main, AssistManifestDigest: receipt.ManifestDigest})
	}})
	secrets := o.secretDeliveryHandler(o.brokerAuthentication().Authenticate)
	mux := http.NewServeMux()
	mux.Handle(secretstore.BrokerPath, secrets)
	mux.Handle(sourcedelivery.PodEvidencePath, o.podEvidenceHandler(authentication.Authenticate))
	mux.Handle("/", source)
	o.c.source = mux
	return Part{Name: "source"}, ctx.Err()
}
func (o *serverOwners) sourceRun(ctx context.Context, id string) (sourcedelivery.Run, error) {
	r, err := o.sourceOwner(ctx, id)
	return sourcedelivery.Run{ID: r.ID, AssistRequested: r.Origin.AssistRequested, Locator: id, Admission: r.Admission, Namespace: r.Admission.Identity.Namespace, Workflow: r.Origin.WorkflowName, UID: r.Origin.NativeUID(), Terminal: terminalRun(r.Status)}, err
}
func (o *serverOwners) sshIdentity(ctx context.Context, key ssh.PublicKey) (sshserver.Identity, error) {
	who, err := (currentAuthority{o}).byFingerprint(ctx, ssh.FingerprintSHA256(key), "ssh")
	if err != nil {
		problem := publicerr.Classify(err)
		if problem.Code() == publicerr.NotFound || problem.Code() == publicerr.Forbidden {
			return sshserver.Identity{}, &sshserver.UnregisteredError{Revoked: problem.ID == identityRevokedID}
		}
		return sshserver.Identity{}, err
	}
	return sshserver.Identity{Actor: who.Identity, Fingerprint: who.Fingerprint, CanAccess: who.CanTouchRepository}, nil
}
func (o *serverOwners) gitSession(ctx context.Context, s sshserver.Session) (result error) {
	o.c.health.mu.RLock()
	started := o.c.health.started
	o.c.health.mu.RUnlock()
	if !started {
		return publicerr.New(publicerr.Unavailable, "Server is not ready; Git did not start.", "Wait for the server to be ready, then retry the Git command.", nil)
	}
	cacheOwnsRefusal := false
	defer func() {
		if result != nil && !cacheOwnsRefusal {
			result = errors.Join(result, o.refusedSession(ctx, s, result))
		}
	}()
	who, err := (currentAuthority{o}).byFingerprint(ctx, s.Identity.Fingerprint, "ssh")
	if err != nil {
		return err
	}
	s.Identity.Actor = who.Identity
	repo, err := service.ResolveRepository(ctx, o.c.store, who, s.Command.Repository)
	if err != nil {
		if publicerr.Classify(err).Code() == publicerr.NotFound {
			return publicerr.New(publicerr.NotFound, "Repository not found.", "This repository is not registered here; run oberth repo list to see registered repositories.", nil)
		}
		return err
	}
	if repo.Archived {
		return publicerr.New(publicerr.NotFound, "Repository is not available.", "Ask an administrator to register an active repository.", nil)
	}
	if err := o.cache.Init(ctx, s.Command.Repository); err != nil {
		return err
	}
	if s.Command.Service == "git-upload-pack" {
		return o.cache.Upload(ctx, s.Command.Repository, gitcache.ServiceIO{Input: s.Input, Output: s.Output, Diagnostics: s.Diagnostics, Begin: s.Begin, End: s.End})
	}
	policy, err := (currentAuthority{o}).KeyPolicy(ctx, who)
	if err != nil {
		return err
	}
	head, err := o.receiveHead(ctx, s.Command.Repository)
	if err != nil {
		return err
	}
	cacheOwnsRefusal = true
	return o.cache.Receive(ctx, gitcache.ReceiveRequest{Repository: s.Command.Repository, Actor: who.Identity, Fingerprint: who.Fingerprint, AllowDefault: !policy.Agent, AlwaysRun: !policy.Agent, Admission: gitcache.ReleaseAdmission{DefaultBranch: head.Name, SHA: head.CommitSHA}, Input: s.Input, Output: s.Output, Diagnostics: s.Diagnostics, Begin: s.Begin, End: s.End, Deliver: o.deliver, Observed: func(agent, host string) {
		o.observePush(who, agent, host)
	}})
}

func (o *serverOwners) receiveHead(ctx context.Context, repository string) (gitport.Ref, error) {
	head, err := o.cache.ResolveRef(ctx, repository, o.settings.DefaultBranch)
	var absent *gitport.AbsentError
	if !errors.As(err, &absent) {
		return head, err
	}
	liveErr := o.cache.DefaultHead(ctx, repository)
	var empty *gitport.EmptyRepositoryError
	if errors.As(liveErr, &empty) {
		return gitport.Ref{Name: o.settings.DefaultBranch}, nil
	}
	if liveErr != nil {
		return head, liveErr
	}
	return head, err
}

func (o *serverOwners) assistSource(ctx context.Context, r sourcedelivery.Run, b sourcecontract.Binding, stage sourcedelivery.Staged) (sourcedelivery.Staged, error) {
	overlay, err := o.native.AssistStage(ctx, argojob.AssistDelivery{RunID: r.ID, Namespace: r.Namespace, Workflow: r.Workflow, UID: r.UID, PodUID: r.PodUID, AssistRequested: r.AssistRequested}, b, stage.Body)
	if err != nil {
		return stage, err
	}
	stage.Body = overlay.Body
	stage.AssistManifest = overlay.Manifest
	stage.Bytes += overlay.ByteDelta
	return stage, nil
}

func (o *serverOwners) observePush(who actor.Actor, agent, host string) {
	if o.c.api != nil {
		o.c.api.ObservePush(who, agent, host)
	}
}
