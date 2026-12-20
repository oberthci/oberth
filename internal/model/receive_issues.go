package model

import "context"

type receiveIssueLookupKey struct{}

// WithReceiveIssueLookup carries the Git adapter's range reader to acceptance.
// Its lifetime is that of the native receive record, including crash replay.
func WithReceiveIssueLookup(ctx context.Context, lookup func(context.Context, CIRequest) []int64) context.Context {
	return context.WithValue(ctx, receiveIssueLookupKey{}, lookup)
}

func ReceiveIssueLookup(ctx context.Context) func(context.Context, CIRequest) []int64 {
	lookup, _ := ctx.Value(receiveIssueLookupKey{}).(func(context.Context, CIRequest) []int64)
	return lookup
}
