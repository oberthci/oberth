package main

import (
	"context"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

const (
	archiveCompletionUnknownReason = "archive completion unknown"
	archiveCompletionUnknownRemedy = "Keep these logs until native collection and durable receipt transfer are proved."
)

// A terminal verdict or absent native object does not prove archive handoff.
// No destructive intent may start without affirmative durable transfer proof.
func (serverLogs) PreparePurge(_ context.Context, _ stateport.Run) error {
	return publicerr.New(publicerr.Conflict, archiveCompletionUnknownReason, archiveCompletionUnknownRemedy, nil)
}
