package client

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/reponame"
	"github.com/oberthci/oberth/internal/sourcecontract"
)

func TestChannelNoticePreservesValidSources(t *testing.T) {
	repo := "origin/" + strings.Repeat("a", 64) + "/" + strings.Repeat("b", 64)
	if _, err := reponame.ParseRepository(repo); err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{"refs/heads/fix/c++", "refs/heads/café", "refs/tags/" + strings.Repeat("a", 255)} {
		if err := sourcecontract.ValidatePublicRef(ref); err != nil {
			t.Fatal(err)
		}
		for _, kind := range []string{"run.held", "run.hold_ended", "run.finished"} {
			fact := channelFact(model.AgentEvent{ID: 1, Kind: kind, RunID: "invented-run", Repo: repo, Ref: ref})
			if fact.Meta["repo"] != repo || fact.Meta["ref"] != ref {
				t.Fatalf("%s lost valid source: %v", kind, fact.Meta)
			}
		}
	}
}

func TestChannelNoticeRejectsInvalidSources(t *testing.T) {
	for _, ref := range []string{"refs/heads/" + strings.Repeat("a", 256), "refs/heads/topic\nnext", "refs/heads/topic name", "refs/heads/topic..next"} {
		fact := channelFact(model.AgentEvent{ID: 1, Kind: "run.finished", RunID: "invented-run", Repo: "origin/team/invalid name", Ref: ref})
		if fact.Meta["repo"] != "" || fact.Meta["ref"] != "" {
			t.Fatal("invalid source entered notice", fact)
		}
	}
}
