package gitcache

import (
	"bytes"
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/oberthci/oberth/internal/boundedio"
	"github.com/oberthci/oberth/internal/gitoid"
	"github.com/oberthci/oberth/internal/model"
)

const maxCommitRangeBytes = 4 << 20

// One bounded Git query serves both kinds of evidence. Overflow declines
// attribution without preventing receive delivery or promotion.
func (c *Cache) readCommitRange(ctx context.Context, path, base, result string) (commitRange, error) {
	scan := newCommitRangeScan()
	err := c.run(ctx, command{dir: path, args: commitRangeArgs(base, result), output: scan})
	evidence, overflow := scan.result()
	if overflow != nil {
		if c.config.Log != nil {
			c.config.Log(reasonCommitRangeLarge, path+": "+base+".."+result)
		}
		return commitRange{}, nil
	}
	return evidence, err
}

// The newest commits of a longer range still name their issues.
const maxRangeCommits = 10_000

func commitRangeArgs(base, result string) []string {
	args := []string{"log", "--max-count=" + strconv.Itoa(maxRangeCommits), "--format=%H%x00%P%x00%B%x00", result}
	if base != "" {
		args = append(args, "^"+base)
	}
	return append(args, "--")
}

type commitRange struct {
	strict   map[string]string
	mentions []int64
	reverts  []string
}

type commitRangeScan struct {
	field             []byte
	sha               string
	merge             bool
	bad               bool
	overflow          bool
	part, count, size int
	strict            map[string]string
	subjects          map[string]string
	reverts           []string
	sawMerge          bool
}

func newCommitRangeScan() *commitRangeScan {
	return &commitRangeScan{strict: map[string]string{}, subjects: map[string]string{}}
}

func (s *commitRangeScan) Write(data []byte) (int, error) {
	size := len(data)
	if s.overflow || size > maxCommitRangeBytes-s.size {
		s.overflow = true
		return 0, &boundedio.LimitError{Limit: maxCommitRangeBytes}
	}
	s.size += size
	for len(data) != 0 {
		part, rest, complete := bytes.Cut(data, []byte{0})
		s.field = append(s.field, part...)
		if !complete {
			break
		}
		s.readField(string(s.field))
		s.field = s.field[:0]
		data = rest
	}
	return size, nil
}

func (s *commitRangeScan) readField(field string) {
	switch s.part {
	case 0:
		s.sha = strings.TrimSpace(field)
		s.bad = s.bad || !gitoid.Valid(s.sha)
	case 1:
		s.merge = len(strings.Fields(field)) > 1
		s.sawMerge = s.sawMerge || s.merge
	case 2:
		s.recordMessage(strings.TrimSpace(field))
	}
	s.part = (s.part + 1) % 3
}

func (s *commitRangeScan) recordMessage(message string) {
	s.count++
	if s.count > 1000 || s.sawMerge {
		s.strict = nil
	}
	if s.strict != nil {
		s.strict[s.sha] = message
	}
	reverts := model.PromotionMessageReverts(message)
	s.reverts = append(s.reverts, reverts...)
	if !s.merge && len(reverts) == 0 {
		subject, _, _ := strings.Cut(message, "\n")
		if strings.Contains(subject, "(#") {
			s.subjects[s.sha] = strings.Clone(subject)
		}
	}
}

func (s *commitRangeScan) result() (commitRange, error) {
	if s.overflow {
		return commitRange{}, &boundedio.LimitError{Limit: maxCommitRangeBytes}
	}
	if s.bad || s.part != 0 || len(bytes.TrimSpace(s.field)) != 0 {
		return commitRange{}, nil
	}
	out := commitRange{strict: s.strict, mentions: model.CommitIssueMentions(s.subjects, s.reverts)}
	if s.count <= 1000 {
		slices.Sort(s.reverts)
		out.reverts = slices.Compact(s.reverts)
	}
	return out, nil
}
