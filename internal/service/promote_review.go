package service

import (
	"context"
	"io/fs"

	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
)

func (p promotionPolicy) validReview() bool {
	if p.RequireReview == 0 {
		return len(p.ReviewPaths) == 0
	}
	if p.RequireReview != 1 || len(p.ReviewPaths) > 32 {
		return false
	}
	for _, glob := range p.ReviewPaths {
		if glob == "." || !fs.ValidPath(glob) || !stateport.ValidRefGlob(glob) {
			return false
		}
	}
	return true
}

// Only a complete diff of the prepared change can exempt a scoped promotion.
// A merge result can differ from the source commit that needs approval.
func (p promotionPolicy) needsReview(ctx context.Context, git MovingGit, v model.Promotion) bool {
	if p.RequireReview == 0 || len(p.ReviewPaths) == 0 {
		return p.RequireReview == 1
	}
	base := gitport.Revision{Repository: v.Repo, Commit: v.BaseSHA}
	changed, err := git.SourceChanges(ctx, base, v.ResultSHA, sourcecontract.MaxTreeEntries)
	if err != nil || changed == nil {
		return true
	}
	for name := range changed {
		for _, glob := range p.ReviewPaths {
			if stateport.MatchRefGlob(glob, name) {
				return true
			}
		}
	}
	return false
}
