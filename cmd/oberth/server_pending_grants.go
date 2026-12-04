package main

import (
	"context"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func (o *serverOwners) pendingGrants(ctx context.Context, a actor.Actor, repo stateport.Repository) ([]admissioncontract.Finding, error) {
	return o.wiring.PendingGrants(ctx, app.Request{RepositoryID: repo.ID, Repository: repo.Canonical, Actor: a, Trigger: model.TriggerBranch})
}
