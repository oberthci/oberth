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
	// Git's ref grammar admits quotes, angle brackets and any non-ASCII text;
	// a push carries only bounded identifier characters, else an empty ref.
	if sourcecontract.ValidatePublicRef(e.Ref) == nil {
		ref = model.CIFactIdentifier(e.Ref, len(e.Ref))
	}
	return repo, ref
}
