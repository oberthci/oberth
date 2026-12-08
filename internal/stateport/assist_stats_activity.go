package stateport

import (
	"cmp"
	"slices"

	"github.com/oberthci/oberth/internal/model"
)

func (a *assistAccumulator) activity(r Run) {
	a.counts.RunCount = 1
	a.execs = []float64{float64(a.counts.ExecSessions)}
	a.holds = []float64{float64(a.counts.HoldsOffered)}
	a.resumes = []float64{float64(a.counts.Resumes)}
	a.maxResumes = a.counts.Resumes
	a.topExec = topContributors(nil, []model.AssistRunContribution{{ID: r.ID, Repo: r.Repo, Count: a.counts.ExecSessions}})
	a.topHold = topContributors(nil, []model.AssistRunContribution{{ID: r.ID, Repo: r.Repo, Count: a.counts.HoldsOffered}})
}

func (a *assistAccumulator) mergeActivity(v *assistAccumulator) {
	a.counts.RunCount += v.counts.RunCount
	a.execs = append(a.execs, v.execs...)
	a.holds = append(a.holds, v.holds...)
	a.resumes = append(a.resumes, v.resumes...)
	a.maxResumes = max(a.maxResumes, v.maxResumes)
	a.topExec = topContributors(a.topExec, v.topExec)
	a.topHold = topContributors(a.topHold, v.topHold)
}

func topContributors(current, incoming []model.AssistRunContribution) []model.AssistRunContribution {
	for _, r := range incoming {
		if r.Count > 0 {
			current = append(current, r)
		}
	}
	slices.SortFunc(current, func(a, b model.AssistRunContribution) int {
		if n := cmp.Compare(b.Count, a.Count); n != 0 {
			return n
		}
		if n := cmp.Compare(a.Repo, b.Repo); n != 0 {
			return n
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return current[:min(5, len(current))]
}

func contributorShares(top []model.AssistRunContribution, total int) []model.AssistRunContribution {
	out := make([]model.AssistRunContribution, len(top))
	for i, r := range top {
		r.SharePercent = 100 * float64(r.Count) / float64(total)
		out[i] = r
	}
	return out
}

func (a *assistAccumulator) activityResult(c *model.AssistStatsCounts) {
	c.MedianExecSessionsPerRun = statsMedian(a.execs)
	c.MedianHoldsOfferedPerRun = statsMedian(a.holds)
	c.MedianResumesPerRun = statsMedian(a.resumes)
	c.TopExecRuns = contributorShares(a.topExec, c.ExecSessions)
	c.TopHoldRuns = contributorShares(a.topHold, c.HoldsOffered)
	skew := a.maxResumes*4 > c.Resumes
	for _, v := range []struct {
		top   []model.AssistRunContribution
		total int
	}{{a.topExec, c.ExecSessions}, {a.topHold, c.HoldsOffered}} {
		skew = skew || (len(v.top) > 0 && v.top[0].Count*4 > v.total)
	}
	if skew {
		c.SkewNote = "one run exceeds 25% of activity"
	}
}
