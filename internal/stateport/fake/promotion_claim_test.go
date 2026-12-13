package fake

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/model"
)

func TestPromotionAttributionRespectsClaimOwner(t *testing.T) {
	for _, mode := range []string{"ended", "expired", "own live", "other live", "restricted ended"} {
		t.Run(mode, func(t *testing.T) {
			f, now := importReleaseFixture(t)
			f.data.now = now
			who := actor.Actor{Identity: "keeper", AuthMethod: "ssh", Admin: true, Scope: []string{"origin"}}
			v := model.Issue{ID: 1, Kind: model.IssueManual, State: model.IssueOpen, Repo: "origin/team/repo", Upstream: "origin", Branch: "refs/heads/another", Lock: &model.IssueLock{Owner: who.Identity, Agent: "owner-agent", ExpiresAt: now.Add(time.Hour)}}
			switch mode {
			case "ended", "restricted ended":
				v.Lock.EndedAt = new(now.Add(-6 * time.Hour))
			case "expired":
				v.Lock.ExpiresAt = now.Add(-6 * time.Hour)
			case "other live":
				v.Lock.Owner = "another-worker"
			}
			if mode == "restricted ended" {
				who.Admin, who.Scope = false, []string{"origin", ":push"}
			}
			if err := f.data.saveIssue(v); err != nil {
				t.Fatal(err)
			}
			p := model.Promotion{Repo: v.Repo, Actor: who.Identity, Caller: who, Commits: map[string]string{"fix": "fix: repair (#1)"}}
			got := f.data.promotionIssueIDs(t.Context(), p)
			if (len(got) == 1) != (mode != "other live" && mode != "restricted ended") {
				t.Fatal("wrong claim authority", got)
			}
		})
	}
}
