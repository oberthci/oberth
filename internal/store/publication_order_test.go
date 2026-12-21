package store

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stateport/contracttest"
)

func TestPublicationChronologicalPages(t *testing.T) {
	options := testOptions()
	now := options.Clock()
	options.Clock = func() time.Time { return now }
	s := testStoreWithOptions(t, options)
	repo := atomicRepository(t, s)
	contracttest.PublicationOrder(t, s, repo.Canonical, func(at time.Time) { now = at })
}
