//go:build !linux

package argojob

import (
	"context"

	"github.com/oberthci/oberth/internal/assistpatch"
)

func quiesceHoldProcesses(context.Context) error {
	return assistpatch.Refuse("hold process scan unavailable")
}
