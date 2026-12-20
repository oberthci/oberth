//go:build !linux

package argojob

import (
	"context"
	"errors"
)

func quiesceHoldProcesses(ctx context.Context) error {
	return sweepHoldProcesses(ctx, func(context.Context) (string, error) {
		return "", errors.New("container process inspection requires Linux procfs")
	})
}

func prepareHoldInspection(context.Context) (func(context.Context) error, error) {
	return nil, errors.New("container process inspection requires Linux procfs")
}
