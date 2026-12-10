package main

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/publicerr"
)

// The released failure explanation must survive whether the read fails or
// succeeds with retained bytes and a warning.
func TestReleasedUnknownHoldFailureExplanation(t *testing.T) {
	f, pods, caller := heldLogReader(t)
	pods.fault = errors.New("private transport failure")
	pods.ExecFunc = func(context.Context, argojob.ExecRequest) error { return io.ErrUnexpectedEOF }
	f.observe(t)
	f.owner.native = f.observed
	holds, err := f.owner.native.LiveHolds(t.Context(), f.run)
	if err != nil || len(holds) != 1 || !holds[0].AvailabilityUnknown {
		t.Fatal(holds, err)
	}
	read, err := f.svc.PrepareRunLogs(liveLogContext(t), caller, apicontract.RunLogsArgs{ID: f.run.ID, Step: "build", Tail: new(true)})
	if err != nil {
		t.Fatal(err)
	}
	result, err := read(liveLogContext(t))
	reason, remedy := result.Meta.Reason, result.Meta.Detail
	if err != nil {
		failure := publicerr.Classify(err)
		reason, remedy = failure.Reason(), failure.Remedy()
	}
	if reason != "Live log is unavailable." || remedy != "Read the run status and retry the log; ask the operator to check Pod log access if it persists." {
		t.Fatal("released failure explanation was lost", result, err)
	}
}
