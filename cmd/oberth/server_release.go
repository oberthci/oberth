package main

import (
	"context"

	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
)

func (o *serverOwners) beginRelease(ctx context.Context, repository string) (func(), error) {
	return o.cache.BeginReceive(ctx, gitcache.ReceiveRequest{Repository: repository, Deliver: o.deliver})
}

func (o *serverOwners) deliverStartTag(ctx context.Context, r app.Request) error {
	return o.cache.DeliverReleaseTag(ctx, model.Publication{ID: "release:" + r.RunID, Actor: r.Actor.Identity, Repo: r.Repository, Ref: r.Ref.Name, ObjectSHA: r.Ref.ObjectSHA, CommitSHA: &r.Ref.CommitSHA, PreviousSHA: new("")})
}

func (o *serverOwners) resolveRelease(ctx context.Context, repo stateport.Repository, r *app.Request, rerunOf string) error {
	if rerunOf != "" {
		old, err := o.c.store.Run(ctx, rerunOf)
		if err != nil {
			return err
		}
		r.Original, r.Release = &old, old.Release
		if !old.Release {
			if !service.IsReleaseTag(r.Ref.Name) {
				return nil
			}
			// A CI-only tag has no release facts to retain or version to reuse.
			r.Original = nil
		}
	} else if !service.IsReleaseTag(r.Ref.Name) {
		return nil
	}
	head, err := o.ReleaseTag(ctx, repo, r.Ref)
	r.Release, r.ReleaseHead = err == nil, head
	return err
}
