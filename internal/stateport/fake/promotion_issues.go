package fake

import (
	"context"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"slices"
	"strings"
)

func (m *runMemory) promotionIssueIDs(ctx context.Context, p model.Promotion) []int64 {
	if !p.Caller.CanTouchRepository(p.Repo) {
		return nil
	}
	subjects, branches := model.PromotionCommitIssues(p.Commits)
	ids := []int64{}
	for _, v := range m.issues {
		if !promotionIssueInRepository(v, p.Repo) {
			continue
		}
		head := m.receivedHeads[v.Repo+"\x00"+v.Branch].ObjectSHA
		_, contained := p.Commits[head]
		if !subjects[v.ID] && (!branches || head == "" || !contained) {
			continue
		}
		observed := m.withIssueWork(ctx, v, stateport.IssueScope{Global: true}, m.now)
		if (stateport.Action{Actor: p.Actor, Caller: p.Caller}).CheckIssueAttribution(observed, m.now) == nil {
			ids = append(ids, v.ID)
		}
	}
	if len(ids) > 10 {
		return nil
	}
	slices.Sort(ids)
	return ids
}

func promotionIssueInRepository(v model.Issue, repo string) bool {
	return v.Repo == repo && v.Upstream == strings.SplitN(repo, "/", 2)[0] && v.Kind == model.IssueManual && v.State == model.IssueOpen
}
