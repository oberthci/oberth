// Package testdb creates isolated current-schema databases for tests.
// Spec: docs/plans/c7-durable-state.md#owned-data-and-public-contract
package testdb

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/store"
)

// IssueDeliveryBudget is longer than any node load: tests that assert issue
// rows, delivery, progress or counts use it, because the product default is
// wall time. Tests about that default set their own value.
const IssueDeliveryBudget = time.Minute

// Options are the product defaults with the test delivery budget.
func Options(clock func() time.Time) store.Options {
	options := store.DefaultOptions(clock)
	options.IssueDeliveryBudget = IssueDeliveryBudget
	return options
}

func Open(t *testing.T, options store.Options) *store.Store {
	t.Helper()
	state, err := store.Create(t.Context(), filepath.Join(t.TempDir(), "state.sqlite"), options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := state.Close(); err != nil {
			t.Error(err)
		}
	})
	return state
}
