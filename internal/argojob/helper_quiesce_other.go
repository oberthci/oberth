//go:build !linux

package argojob

import (
	"context"
)

func quiesceHoldProcesses(context.Context) error {
	return holdProcessFailure("hold process scan unavailable", "Container process inspection requires Linux procfs.")
}
