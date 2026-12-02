package store

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"golang.org/x/sync/singleflight"
)

// Only overlapping raw queries share work. The complete filter and committed
// generation exclude different scopes and late joins to older snapshots. Service
// readers still own independent live authorization and public projection.
func (s *Store) sharedEventPage(ctx context.Context, filter stateport.EventFilter, read func(context.Context, stateport.EventFilter) (model.EventPage, error)) (model.EventPage, error) {
	filter.Repositories = slices.Clone(filter.Repositories)
	filter.Upstreams = slices.Clone(filter.Upstreams)
	filter.RunIDs = slices.Clone(filter.RunIDs)
	filter.Kinds = slices.Clone(filter.Kinds)
	filter.RefsGlob = slices.Clone(filter.RefsGlob)
	key := encode(struct {
		Filter     stateport.EventFilter
		Generation uint64
	}{filter, s.eventGeneration.Load()})
	value, err := sharedStoreRead(ctx, &s.eventReads, key, func(ctx context.Context) (model.EventPage, error) {
		return read(ctx, filter)
	})
	return value.Clone(), err
}

// A first reader's cancellation ends its SQL query; remaining callers reattach
// with their own budgets. Completed results are removed by the group immediately.
func sharedStoreRead[T any](ctx context.Context, group *singleflight.Group, key string, read func(context.Context) (T, error)) (T, error) {
	var zero T
	for {
		if err := ctx.Err(); err != nil {
			return zero, err
		}
		done := group.DoChan(key, func() (value any, err error) {
			// Recover here: singleflight otherwise re-panics outside the caller.
			defer func() {
				if cause := recover(); cause != nil {
					value, err = nil, databaseError(fmt.Errorf("shared store read panicked: %v", cause))
				}
			}()
			value, err = read(ctx)
			if cause := ctx.Err(); cause != nil {
				return nil, cause
			}
			return value, err
		})
		select {
		case <-ctx.Done():
			return zero, ctx.Err()
		case result := <-done:
			if result.Err != nil && (errors.Is(result.Err, context.Canceled) || errors.Is(result.Err, context.DeadlineExceeded)) && ctx.Err() == nil {
				continue
			}
			if result.Err != nil {
				return zero, result.Err
			}
			return result.Val.(T), nil
		}
	}
}
