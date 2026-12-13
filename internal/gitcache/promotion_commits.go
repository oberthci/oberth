package gitcache

import (
	"context"
	"errors"
	"github.com/oberthci/oberth/internal/boundedio"
	"github.com/oberthci/oberth/internal/gitoid"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/model"
	"strings"
)

// Only the new source range provides batch evidence. Overflow declines batch
// attribution without preventing promotion; old history is never scanned on reads.
func (c *Cache) promotionCommits(ctx context.Context, path string, r gitport.PromotionRequest, result string) (map[string]string, []string, error) {
	args := []string{"log", "--max-count=1001", "--format=%H%x00%P%x00%B%x00", result}
	if r.Target.CommitSHA != "" {
		args = append(args, "^"+r.Target.CommitSHA)
	}
	args = append(args, "--")
	data, err := c.capture(ctx, command{dir: path, args: args}, 4<<20)
	if err != nil {
		var limit *boundedio.LimitError
		if errors.As(err, &limit) {
			return nil, nil, nil
		}
		return nil, nil, err
	}
	commits, reverts := promotionCommitRecords(data)
	return commits, reverts, nil
}

func promotionCommitRecords(data []byte) (map[string]string, []string) {
	fields := strings.Split(string(data), "\x00")
	if len(fields) > 3001 || len(fields)%3 != 1 || strings.TrimSpace(fields[len(fields)-1]) != "" {
		return nil, nil
	}
	commits := map[string]string{}
	merge := false
	for i := 0; i+2 < len(fields); i += 3 {
		sha := strings.TrimSpace(fields[i])
		if !gitoid.Valid(sha) {
			return nil, nil
		}
		message := strings.TrimSpace(fields[i+2])
		if len(strings.Fields(fields[i+1])) > 1 {
			merge = true
		}
		commits[sha] = message
	}
	reverts := model.PromotionRevertedCommits(commits)
	if merge {
		return nil, reverts
	}
	return commits, reverts
}
