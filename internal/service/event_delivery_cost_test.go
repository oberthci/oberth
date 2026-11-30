package service_test

import (
	"context"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestEventDeliveryRecheckSkipsUnusedCatalogExpansion(t *testing.T) {
	f := setup(t)
	f.seed("running")
	f.store.native.SeedEvent(event(0))
	scopeAtRead, authorityAtRead := 0, 0
	f.c.Events = eventHook{EventStore: f.store, read: func(ctx context.Context, q stateport.EventFilter) (model.EventPage, error) {
		page, err := f.store.Events(ctx, q)
		calls := f.store.Calls()
		scopeAtRead, authorityAtRead = calls["RepositoryScope"], calls["Current"]
		return page, err
	}}
	f.restart(t)
	page, err := f.s.EventsWait(t.Context(), caller(), eventsInput{})
	if err != nil || len(page.Events) != 1 {
		t.Fatal("event delivery refused", page, err)
	}
	calls := f.store.Calls()
	if calls["RepositoryScope"] != scopeAtRead {
		t.Fatal("delivery rebuilt an unused catalogue scope", scopeAtRead, calls["RepositoryScope"])
	}
	if calls["Current"] <= authorityAtRead {
		t.Fatal("delivery skipped current authority confirmation", authorityAtRead, calls["Current"])
	}
}
