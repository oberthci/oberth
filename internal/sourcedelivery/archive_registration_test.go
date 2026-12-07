package sourcedelivery_test

import (
	"context"
	"github.com/oberthci/oberth/internal/publicerr"
	"testing"

	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/sourcedelivery"
)

func TestArchiveSourceRegistersBeforeWorkAndJoinsResult(t *testing.T) {
	c := deliveryRulesConfig()
	active, closed := false, false
	c.BeginDelivery = func(ctx context.Context, _ sourcedelivery.Caller) (context.Context, func(), error) {
		active = true
		return ctx, func() { active = false; closed = true }, nil
	}
	stage := c.Stage
	run := c.Run
	c.Run = func(ctx context.Context, id string) (sourcedelivery.Run, error) {
		if !active {
			t.Fatal("source lookup began before callback registration")
		}
		return run(ctx, id)
	}
	c.Stage = func(ctx context.Context, b sourcecontract.Binding) (sourcedelivery.Staged, error) {
		if !active {
			t.Fatal("source work began before callback registration")
		}
		return stage(ctx, b)
	}
	reply := requestRulesSource(t, sourcedelivery.New(c), sourcecontract.Descriptor{Version: 1, Kind: sourcecontract.Main})
	if reply.Code != 200 || !closed || active {
		t.Fatal("source callback outlived request", reply.Code, closed, active)
	}
}

func TestArchiveSourceRegistrationRefusalDoesNoWork(t *testing.T) {
	c := deliveryRulesConfig()
	c.BeginDelivery = func(ctx context.Context, _ sourcedelivery.Caller) (context.Context, func(), error) {
		return ctx, nil, publicerr.New(publicerr.Unavailable, "Archive is being sealed", "Read the archive after the writer finishes.", nil)
	}
	c.Stage = func(context.Context, sourcecontract.Binding) (sourcedelivery.Staged, error) {
		t.Fatal("sealed source began work")
		return sourcedelivery.Staged{}, nil
	}
	reply := requestRulesSource(t, sourcedelivery.New(c), sourcecontract.Descriptor{Version: 1, Kind: sourcecontract.Main})
	if reply.Code != 503 {
		t.Fatal("registration refusal was not visible", reply.Code)
	}
}
