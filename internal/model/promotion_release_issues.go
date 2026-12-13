package model

import (
	"math/bits"
	"slices"
)

// PromotionReleaseIssues is batch-only evidence for release heads in one
// repository. Directly linked issues keep the existing ancestry rule.
func PromotionReleaseIssues(promotions []Promotion, repo string, commits ...string) map[string][]int64 {
	heads := make([]issueDeliveryCommit, len(commits))
	for i, commit := range commits {
		heads[i] = issueDeliveryCommit{repo, commit}
	}
	_, parents := promotionHistoryGraph(promotions)
	return newPromotionReleaseIndex(promotions, parents, heads).issues(-1)
}

// ReleasedPromotionIssues returns batch evidence proven by any of the release
// heads. A later invalidation cannot erase an earlier release's evidence.
func ReleasedPromotionIssues(promotions []Promotion, releases map[string][]string) map[string][]int64 {
	byRepo := map[string][]Promotion{}
	for _, p := range promotions {
		byRepo[p.Repo] = append(byRepo[p.Repo], p)
	}
	out := map[string][]int64{}
	for repo, commits := range releases {
		for id, issues := range PromotionReleaseIssues(byRepo[repo], repo, commits...) {
			out[id] = append(out[id], issues...)
		}
	}
	return out
}

type batchIssue struct {
	target string
	id     int64
}

type promotionReleaseWork struct {
	graphBuilds, visitedNodes, visitedEdges int
	membershipPasses, projectedNodes        int
	seedWords                               int
}

type promotionReleaseIndex struct {
	promotions []Promotion
	at         map[issueDeliveryCommit][]Promotion
	reachable  map[issueDeliveryCommit][]uint64
	invalid    map[batchIssue][]uint64
	releases   int
	work       promotionReleaseWork
}

// Propagate release and invalidation membership through the graph together.
// Each node and edge is visited once, sharing packed sets across all heads.
func newPromotionReleaseIndex(promotions []Promotion, parents map[issueDeliveryCommit][]issueDeliveryCommit, heads []issueDeliveryCommit) *promotionReleaseIndex {
	x := &promotionReleaseIndex{promotions: promotions, at: map[issueDeliveryCommit][]Promotion{}, invalid: map[batchIssue][]uint64{}, releases: len(heads)}
	negative := []Promotion{}
	for _, p := range promotions {
		if p.Status != PromotionPassed {
			continue
		}
		key := issueDeliveryCommit{p.Repo, p.ResultSHA}
		x.at[key] = append(x.at[key], p)
		if p.BatchUncertain || len(p.RevertedCommits) > 0 {
			negative = append(negative, p)
		}
	}
	seeds := make(map[issueDeliveryCommit][]int, len(heads)+len(negative))
	for key := range x.at {
		seeds[key] = nil
	}
	for i, head := range heads {
		seeds[head] = append(seeds[head], i)
	}
	graph := newPromotionMembershipGraph(parents, seeds, &x.work)
	// Only reverts and cyclic uncertainty need individual negative signals.
	// Ordinary merges share one propagated release mask per target.
	hasCycles := slices.ContainsFunc(graph.groups, func(group []issueDeliveryCommit) bool { return len(group) > 1 })
	indexed := slices.DeleteFunc(slices.Clone(negative), func(p Promotion) bool { return p.BatchUncertain && !hasCycles })
	x.indexMembership(graph, seeds, indexed)
	x.invalidateIssues(graph, indexed, x.uncertainMembership(graph, negative))
	return x
}

func (x *promotionReleaseIndex) indexMembership(graph *promotionMembershipGraph, seeds map[issueDeliveryCommit][]int, negative []Promotion) {
	words := (x.releases + len(negative) + 63) / 64
	packed := make(map[issueDeliveryCommit][]uint64, len(seeds))
	// Each distinct commit receives at most one seed set. Repeated result
	// records can name the same parent edges many times.
	storage := make([]uint64, len(graph.group)*words)
	x.work.seedWords = len(storage)
	cursor := 0
	seed := func(c issueDeliveryCommit, bit int) {
		value := packed[c]
		if value == nil {
			value = storage[cursor : cursor+words]
			cursor += words
		}
		value[bit/64] |= uint64(1) << (bit % 64)
		packed[c] = value
	}
	for c, indices := range seeds {
		for _, bit := range indices {
			seed(c, bit)
		}
	}
	// Seed parents so an invalidation can only affect ancestor promotions.
	for i, p := range negative {
		for _, parent := range graph.parents[issueDeliveryCommit{p.Repo, p.ResultSHA}] {
			seed(parent, x.releases+i)
		}
	}
	x.reachable = graph.spread(packed)
}

func (x *promotionReleaseIndex) invalidateIssues(graph *promotionMembershipGraph, negative []Promotion, uncertain map[string]map[issueDeliveryCommit][]uint64) {
	for _, p := range x.promotions {
		if p.Status != PromotionPassed || len(p.IssueCommits) == 0 {
			continue
		}
		key := issueDeliveryCommit{p.Repo, p.ResultSHA}
		cyclic := len(graph.groups[graph.group[key]-1]) > 1
		if !cyclic {
			x.invalidateMembership(p, uncertain[p.TargetRef][key], true, nil)
		}
		if len(negative) > 0 {
			x.invalidateLater(p, negative, cyclic)
		}
	}
}

func (x *promotionReleaseIndex) invalidateLater(p Promotion, negative []Promotion, cyclic bool) {
	membership := x.reachable[issueDeliveryCommit{p.Repo, p.ResultSHA}]
	for word := x.releases / 64; word < len(membership); word++ {
		value := membership[word]
		if word == x.releases/64 {
			value &= ^uint64(0) << (x.releases % 64)
		}
		for value != 0 {
			bit := bits.TrailingZeros64(value)
			value &= value - 1
			later := negative[word*64+bit-x.releases]
			if p.TargetRef != later.TargetRef || p.ResultSHA == later.ResultSHA || later.BatchUncertain && !cyclic {
				continue
			}
			x.invalidate(p, later)
		}
	}
}

// Uncertainty invalidates every older basis on its target. Union the release
// masks once per target instead of comparing every basis with every merge.
func (x *promotionReleaseIndex) uncertainMembership(graph *promotionMembershipGraph, negative []Promotion) map[string]map[issueDeliveryCommit][]uint64 {
	seeds := map[string]map[issueDeliveryCommit][]uint64{}
	words := (x.releases + 63) / 64
	for _, p := range negative {
		if !p.BatchUncertain {
			continue
		}
		key := issueDeliveryCommit{p.Repo, p.ResultSHA}
		membership := x.reachable[key]
		if len(membership) == 0 {
			continue
		}
		if seeds[p.TargetRef] == nil {
			seeds[p.TargetRef] = map[issueDeliveryCommit][]uint64{}
		}
		for _, parent := range graph.parents[key] {
			if parent != key {
				seeds[p.TargetRef][parent] = unionReleaseMembership(seeds[p.TargetRef][parent], membership[:words])
			}
		}
	}
	out := map[string]map[issueDeliveryCommit][]uint64{}
	for target, values := range seeds {
		out[target] = graph.spread(values)
	}
	return out
}

func (x *promotionReleaseIndex) invalidate(p, later Promotion) {
	x.invalidateMembership(p, x.reachable[issueDeliveryCommit{later.Repo, later.ResultSHA}], later.BatchUncertain, later.RevertedCommits)
}

func (x *promotionReleaseIndex) invalidateMembership(p Promotion, membership []uint64, uncertain bool, reverted []string) {
	if len(membership) == 0 {
		return
	}
	for _, id := range p.IssueIDs {
		if !uncertain && !slices.ContainsFunc(p.IssueCommits[id], func(sha string) bool { return slices.Contains(reverted, sha) }) {
			continue
		}
		key := batchIssue{p.TargetRef, id}
		invalid := x.invalid[key]
		if invalid == nil {
			invalid = make([]uint64, (x.releases+63)/64)
			x.invalid[key] = invalid
		}
		for i := range invalid {
			invalid[i] |= membership[i]
		}
	}
}

func (x *promotionReleaseIndex) includes(p Promotion, id int64, release int) bool {
	membership := x.reachable[issueDeliveryCommit{p.Repo, p.ResultSHA}]
	if len(membership) == 0 {
		return false
	}
	var invalid []uint64
	if p.IssueCommits != nil {
		if len(p.IssueCommits[id]) == 0 {
			return false
		}
		invalid = x.invalid[batchIssue{p.TargetRef, id}]
	}
	if release >= 0 {
		mask := uint64(1) << (release % 64)
		return membership[release/64]&mask != 0 && (invalid == nil || invalid[release/64]&mask == 0)
	}
	for i := range (x.releases + 63) / 64 {
		value := membership[i]
		if invalid != nil {
			value &^= invalid[i]
		}
		if i == x.releases/64 {
			value &= uint64(1)<<(x.releases%64) - 1
		}
		if value != 0 {
			return true
		}
	}
	return false
}

func (x *promotionReleaseIndex) issues(release int) map[string][]int64 {
	out := map[string][]int64{}
	for _, p := range x.promotions {
		if p.Status != PromotionPassed {
			continue
		}
		for _, id := range p.IssueIDs {
			if x.includes(p, id, release) {
				out[p.ID] = append(out[p.ID], id)
			}
		}
	}
	return out
}
