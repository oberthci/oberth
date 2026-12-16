package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestChannelFirstStartUnknownHoldStopsBeforeSaving(t *testing.T) {
	for _, unknownFirst := range []bool{false, true} {
		t.Run(fmt.Sprint("unknownFirst=", unknownFirst), func(t *testing.T) {
			bindings := fake.Bindings()
			unknown := firstChannelRun()
			unknown.ID = "invented-unreadable"
			runs := []apicontract.RunRecord{firstChannelRun(), unknown}
			if unknownFirst {
				slices.Reverse(runs)
			}
			bindings.RunList.Handler = &fake.Handler[apicontract.RunListArgs, apicontract.RunPage]{Value: apicontract.RunPage{Runs: runs}}
			bindings.EventsWait.Handler = firstChannelEventHandler(t, true)
			lookup := &fake.Handler[apicontract.RunHoldListArgs, apicontract.HoldPage]{}
			lookup.Run = func(context.Context) (apicontract.HoldPage, error) {
				inputs, _, _ := lookup.Observed()
				if inputs[len(inputs)-1].ID == "invented-unreadable" {
					return apicontract.HoldPage{Holds: []model.LiveHold{{AvailabilityUnknown: true}, firstChannelRun().Holds[0]}}, nil
				}
				return apicontract.HoldPage{Holds: firstChannelRun().Holds}, nil
			}
			bindings.RunHoldList.Handler = lookup
			b, _ := channelBootstrapBridge(t, bindings)
			err := b.startChannelAtEnd()
			var problem *publicerr.Error
			if !errors.As(err, &problem) || problem.Reason() != model.AssistanceHoldUnknown {
				t.Fatal("unknown hold did not refuse startup", err)
			}
			if _, err := os.Stat(b.channelDisk.path); !os.IsNotExist(err) || b.channelDisk.saved || b.out.(*bytes.Buffer).Len() != 0 {
				t.Fatal("unknown hold saved a cursor or emitted a partial snapshot", err, b.channelDisk.saved)
			}
		})
	}
}

func TestChannelUnknownRestartPreservesSavedCursor(t *testing.T) {
	bindings := fake.Bindings()
	bindings.RunList.Handler = firstChannelRunHandler(t, true)
	bindings.RunHoldList.Handler = &fake.Handler[apicontract.RunHoldListArgs, apicontract.HoldPage]{Value: apicontract.HoldPage{Holds: []model.LiveHold{{AvailabilityUnknown: true}}}}
	bindings.EventsWait.Handler = &fake.Handler[apicontract.EventsWaitArgs, apicontract.EventResult]{Value: apicontract.EventResult{EventPage: model.EventPage{NextAfterID: 900, Gap: true, PrunedThroughID: 800}}}
	b, cfg := channelBootstrapBridge(t, bindings)
	want := channelCursor{EventID: 600, Sequence: 7}
	if err := b.channelDisk.save(want); err != nil {
		t.Fatal(err)
	}
	var problem *publicerr.Error
	if err := b.startChannelAtEnd(); !errors.As(err, &problem) || problem.Reason() != model.AssistanceHoldUnknown {
		t.Fatal("unknown restart did not refuse startup", err)
	}
	if b.out.(*bytes.Buffer).Len() != 0 {
		t.Fatal("unknown restart emitted a partial snapshot or gap", b.out)
	}
	b.channelDisk.close()
	disk, err := openChannelDisk(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer disk.close()
	if disk.cursor != want {
		t.Fatal("unknown restart advanced the saved cursor", disk.cursor)
	}
}

func TestChannelFirstStartPrunedHoldUsesCurrentList(t *testing.T) {
	bindings := fake.Bindings()
	bindings.RunList.Handler = firstChannelRunHandler(t, true)
	bindings.RunHoldList.Handler = &fake.Handler[apicontract.RunHoldListArgs, apicontract.HoldPage]{Value: apicontract.HoldPage{Holds: firstChannelRun().Holds}}
	bindings.EventsWait.Handler = &fake.Handler[apicontract.EventsWaitArgs, apicontract.EventResult]{Value: apicontract.EventResult{EventPage: model.EventPage{NextAfterID: 900, PrunedThroughID: 800, Gap: true}}}
	b, cfg := channelBootstrapBridge(t, bindings)
	if err := b.startChannelAtEnd(); err != nil {
		t.Fatal(err)
	}
	var frame struct{ Params channelNotice }
	if err := json.Unmarshal(bytes.TrimSpace(b.out.(*bytes.Buffer).Bytes()), &frame); err != nil || frame.Params.Meta["run"] != "invented-run" || frame.Params.Meta["kind"] != "run.held" || frame.Params.Meta["step"] != "node" || frame.Params.Meta["event_id"] != "900" || frame.Params.Meta["sequence"] != "1" {
		t.Fatal("pruned held event lost the current hold", frame, err)
	}
	b.channelDisk.close()
	disk, err := openChannelDisk(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer disk.close()
	if disk.cursor != (channelCursor{EventID: 900, Sequence: 1}) {
		t.Fatal("snapshot delivery did not preserve the current cursor", disk.cursor)
	}
}

func TestChannelHoldSnapshotFiltersUnboundAndEnded(t *testing.T) {
	for _, reason := range []string{"", model.HoldClosedReason, model.HoldReleasedReason} {
		t.Run(reason, func(t *testing.T) {
			run := firstChannelRun()
			run.Holds[0].Reason = reason
			if got := channelHoldSnapshot(run, 900); (len(got) == 1) != (reason == "") {
				t.Fatal("snapshot changed current-hold selection", got)
			}
			run.Holds[0].RunID = "invented-other"
			if got := channelHoldSnapshot(run, 900); len(got) != 0 {
				t.Fatal("snapshot included an unbound hold", got)
			}
		})
	}
}
