package store

import (
	"context"
	"database/sql"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// Claim liveness comes from the same observation as issue lists. The current
// lease store has explicit and run-backed claims; no push-backed claim producer.
func statsClaims(ctx context.Context, tx *sql.Tx, f stateport.AssistStatsFilter) (model.ClaimStats, error) {
	out := stateport.NewClaimStats()
	scope := repositoryIssueScope(f.Repositories)
	scope.sql = "(" + scope.sql + ") AND l.released=0"
	work, err := issueWork(ctx, tx, scope, f.Until)
	if err != nil {
		return out, err
	}
	for _, lock := range work {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		stateport.ObserveClaimStats(&out, lock, f.Until)
	}
	return out, nil
}
