package client

import (
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/reponame"
	"github.com/oberthci/oberth/internal/sourcecontract"
)

func channelSource(e model.AgentEvent) (repo, ref string) {
	if _, err := reponame.ParseRepository(e.Repo); err == nil {
		repo = e.Repo
	}
	if sourcecontract.ValidatePublicRef(e.Ref) == nil {
		ref = e.Ref
	}
	return repo, ref
}
