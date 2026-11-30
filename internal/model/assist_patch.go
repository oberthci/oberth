package model

type assistChain struct {
	links, after map[string]int
	sealed       int
	blocked      AssistPatch
}

// CurrentAssistPatch follows the sealed fold chain, independently of cycle sequence.
// An unverified fork, gap or loop has no readable current patch.
func CurrentAssistPatch(cycles []AssistCycle) AssistPatch {
	chain := assistChain{links: map[string]int{}, after: map[string]int{}}
	for i, c := range cycles {
		if !chain.add(i, c) {
			return AssistPatch{State: "blocked"}
		}
	}
	if chain.sealed == 0 {
		return chain.blocked
	}
	head := chain.head(cycles)
	if head < 0 {
		return AssistPatch{State: "blocked"}
	}
	count, cursor := 1, cycles[head].BeforeDigest
	for {
		i, ok := chain.after[cursor]
		if !ok {
			break
		}
		count++
		if count > chain.sealed {
			return AssistPatch{State: "blocked"}
		}
		cursor = cycles[i].BeforeDigest
	}
	if count != chain.sealed {
		return AssistPatch{State: "blocked"}
	}
	return cycles[head].Patch
}
func (c *assistChain) add(i int, cycle AssistCycle) bool {
	if cycle.Patch.State == "blocked" {
		c.blocked = cycle.Patch
	}
	if cycle.Patch.State != "sealed" {
		return true
	}
	c.sealed++
	if cycle.BeforeDigest == "" || cycle.AfterDigest == "" || cycle.BeforeDigest == cycle.AfterDigest {
		return false
	}
	if _, ok := c.links[cycle.BeforeDigest]; ok {
		return false
	}
	if _, ok := c.after[cycle.AfterDigest]; ok {
		return false
	}
	c.links[cycle.BeforeDigest] = i
	c.after[cycle.AfterDigest] = i
	return true
}
func (c assistChain) head(cycles []AssistCycle) int {
	head := -1
	for _, i := range c.after {
		if _, ok := c.links[cycles[i].AfterDigest]; !ok {
			if head != -1 {
				return -1
			}
			head = i
		}
	}
	return head
}
