package gitcache

import (
	"context"
	"errors"
	"github.com/oberthci/oberth/internal/boundedio"
	"github.com/oberthci/oberth/internal/gitoid"
	"github.com/oberthci/oberth/internal/gitport"
	"strings"
)

// Only the new source range provides batch evidence. Overflow declines batch
// attribution without preventing promotion; old history is never scanned on reads.
func (c *Cache) promotionCommits(ctx context.Context, path string, r gitport.PromotionRequest) (map[string]string, error) {
	args := []string{"log", "--max-count=1001", "--format=%H%x00%P%x00%B%x00", r.Source.Commit}
	if r.Target.CommitSHA != "" {
		args = append(args, "^"+r.Target.CommitSHA)
	}
	args = append(args, "--")
	data, err := c.capture(ctx, command{dir: path, args: args}, 4<<20)
	if err != nil {
		var limit *boundedio.LimitError
		if errors.As(err, &limit) {
			return nil, nil
		}
		return nil, err
	}
	return promotionCommitRecords(data), nil
}

func promotionCommitRecords(data []byte) map[string]string {
	fields := strings.Split(string(data), "\x00")
	if len(fields) > 3001 || len(fields)%3 != 1 || strings.TrimSpace(fields[len(fields)-1]) != "" {
		return nil
	}
	commits := map[string]string{}
	for i := 0; i+2 < len(fields); i += 3 {
		sha := strings.TrimSpace(fields[i])
		if !gitoid.Valid(sha) {
			return nil
		}
		message := strings.TrimSpace(fields[i+2])
		if len(strings.Fields(fields[i+1])) > 1 {
			message = ""
		}
		commits[sha] = message
	}
	return commits
}
