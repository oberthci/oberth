package model

type promotionMembershipGraph struct {
	work    *promotionReleaseWork
	parents map[issueDeliveryCommit][]issueDeliveryCommit
	groups  [][]issueDeliveryCommit
	group   map[issueDeliveryCommit]int
}

// Collapse cycles before propagating membership. Source/result self edges and
// duplicate result records are valid inputs; even cyclic evidence terminates.
func newPromotionMembershipGraph(parents map[issueDeliveryCommit][]issueDeliveryCommit, nodes map[issueDeliveryCommit][]int, work *promotionReleaseWork) *promotionMembershipGraph {
	work.graphBuilds++
	order, low, group := map[issueDeliveryCommit]int{}, map[issueDeliveryCommit]int{}, map[issueDeliveryCommit]int{}
	stack := []issueDeliveryCommit{}
	groups := [][]issueDeliveryCommit{}
	var visit func(issueDeliveryCommit)
	visit = func(c issueDeliveryCommit) {
		if order[c] != 0 {
			return
		}
		work.visitedNodes++
		order[c], low[c] = len(order)+1, len(order)+1
		stack = append(stack, c)
		for _, parent := range parents[c] {
			work.visitedEdges++
			if order[parent] == 0 {
				visit(parent)
				low[c] = min(low[c], low[parent])
			} else if group[parent] == 0 {
				low[c] = min(low[c], order[parent])
			}
		}
		if low[c] != order[c] {
			return
		}
		members := []issueDeliveryCommit{}
		for {
			last := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			group[last] = len(groups) + 1
			members = append(members, last)
			if last == c {
				break
			}
		}
		groups = append(groups, members)
	}
	for c := range nodes {
		visit(c)
	}
	// Include disconnected promotions too: their absence of release evidence
	// must use the same zero membership as any other unreleased node.
	for c := range parents {
		visit(c)
	}
	return &promotionMembershipGraph{parents: parents, groups: groups, group: group, work: work}
}

// Membership sets are immutable. An unbranched stretch shares its child's
// settled set instead of copying a release-sized bitmap at every promotion.
func (g *promotionMembershipGraph) spread(seeds map[issueDeliveryCommit][]uint64) map[issueDeliveryCommit][]uint64 {
	g.work.membershipPasses++
	membership := make([][]uint64, len(g.groups))
	for i, members := range g.groups {
		for _, c := range members {
			g.work.projectedNodes++
			membership[i] = unionReleaseMembership(membership[i], seeds[c])
		}
	}
	// Tarjan emits parents before children, so reverse order settles every
	// child's complete membership before passing it on to its parents.
	for i := len(g.groups) - 1; i >= 0; i-- {
		for _, c := range g.groups[i] {
			for _, parent := range g.parents[c] {
				at := g.group[parent] - 1
				if at != i {
					membership[at] = unionReleaseMembership(membership[at], membership[i])
				}
			}
		}
	}
	out := make(map[issueDeliveryCommit][]uint64, len(g.group))
	for c, group := range g.group {
		out[c] = membership[group-1]
	}
	return out
}

func unionReleaseMembership(a, b []uint64) []uint64 {
	if len(a) == 0 {
		return b
	}
	if len(b) == 0 || &a[0] == &b[0] {
		return a
	}
	onlyA, onlyB := false, false
	for i := range a {
		onlyA = onlyA || a[i]&^b[i] != 0
		onlyB = onlyB || b[i]&^a[i] != 0
	}
	if !onlyB {
		return a
	}
	if !onlyA {
		return b
	}
	out := make([]uint64, len(a))
	for i := range out {
		out[i] = a[i] | b[i]
	}
	return out
}
