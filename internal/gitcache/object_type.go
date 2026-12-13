package gitcache

import (
	"context"
	"errors"
	"strings"

	"github.com/oberthci/oberth/internal/gitport"
)

func (c *Cache) objectType(ctx context.Context, p, oid string) (string, error) {
	// cat-file can print "missing" and exit successfully after a pack read error.
	// Its diagnostics must stop collection before absence can authorize omission.
	detail := &nativeDetail{}
	data, err := c.capture(ctx, command{
		dir: p, args: []string{"cat-file", "--batch-check=%(objecttype)"},
		input: strings.NewReader(oid + "\n"), diagnostics: detail,
	}, 128)
	if detail.Len() > 0 {
		return "", unavailable("git", errors.Join(err, errors.New(strings.TrimSpace(detail.String()))))
	}
	if err != nil {
		return "", err
	}
	if string(data) == oid+" missing" {
		return "", &gitport.AbsentError{Ref: oid}
	}
	return string(data), nil
}
