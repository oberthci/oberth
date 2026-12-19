package main

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/testwait"
)

type fixResumeReporter struct {
	nativeReporter
	stop context.CancelFunc
}

func (r fixResumeReporter) Held(ctx context.Context, h model.HeldNotice) error {
	err := r.nativeReporter.Held(ctx, h)
	r.stop()
	return err
}

func TestFixResumeNoticeKeepsDeadline(t *testing.T) {
	f, _, caller := heldLogReader(t)
	f.owner.service = f.svc
	ctx, cancel := testwait.Context(t)
	defer cancel()
	f.config.Reporter = fixResumeReporter{nativeReporter{f.owner}, cancel}
	if err := argojob.New(f.config).Run(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	call, err := f.svc.PrepareRunHoldList(t.Context(), caller, apicontract.RunHoldListArgs{ID: f.run.ID})
	if err != nil {
		t.Fatal(err)
	}
	list, err := call(t.Context())
	if err != nil || len(list.Holds) != 1 {
		t.Fatal(list, err)
	}
	h := list.Holds[0]
	// A live row tells its own clock; only the journal keeps the notice deadline.
	if h.End.IsZero() || !h.HoldDeadline.IsZero() {
		t.Fatal("hold row lost its live deadline or repeated the recorded one", h)
	}
	checkFixResumeJournal(t, f, h)
}

func checkFixResumeJournal(t *testing.T, f *heldStatusFixture, h model.LiveHold) {
	t.Helper()
	page, err := f.owner.c.store.Events(t.Context(), stateport.EventFilter{RunIDs: []string{f.run.ID}, Kinds: []model.EventKind{model.EventRunHeld}, Limit: 10})
	if err != nil || len(page.Events) != 1 {
		t.Fatal(page, err)
	}
	var got model.HeldNotice
	if err := json.Unmarshal(page.Events[0].Data, &got); err != nil || !got.HoldDeadline.Equal(h.End) {
		t.Fatal("journal lost live diagnostic", got, err)
	}
}
