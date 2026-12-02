package apicontract

import (
	"context"
	"errors"
)

type nativeLogReservationKey struct{}

// WithNativeLogReservation lets a short native read share the authenticated
// transport's stream budget without charging retained reads against that budget.
func WithNativeLogReservation(ctx context.Context, reserve func() (func(), error)) context.Context {
	return context.WithValue(ctx, nativeLogReservationKey{}, reserve)
}

// ReserveNativeLog reserves one native read until the returned release is called.
func ReserveNativeLog(ctx context.Context) (func(), error) {
	reserve, ok := ctx.Value(nativeLogReservationKey{}).(func() (func(), error))
	if !ok {
		return nil, errors.New("native log reservation is unavailable")
	}
	return reserve()
}
