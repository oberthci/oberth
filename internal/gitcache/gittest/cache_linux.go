package gittest

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/gitcache"
)

// CacheWithDiagnostics composes real Git logging with a caller-owned fake clock.
func (f *Fixture) CacheWithDiagnostics(t *testing.T, log func(string, string), now func() time.Time) *gitcache.Cache {
	t.Helper()
	return f.cache(t, nil, log, now)
}
