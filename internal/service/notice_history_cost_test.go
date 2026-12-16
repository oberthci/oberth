package service_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

type noticeWork struct {
	pages, decoded, endPages, historyPages int
}

func TestNoticeHistoryReadBudget(t *testing.T) {
	for _, history := range []int{50, 500, 1000} {
		t.Run(fmt.Sprint(history), func(t *testing.T) { checkNoticeHistoryBudget(t, history) })
	}
}

func checkNoticeHistoryBudget(t *testing.T, history int) {
	t.Helper()
	f, db, first := observationHoldFixture(t)
	original := first.HeldNotice
	if err := f.s.Held(t.Context(), original); err != nil {
		t.Fatal(err)
	}
	writes := noticeHistory(t, original, history)
	if err := db.RecordEvents(t.Context(), writes); err != nil {
		t.Fatal(err)
	}
	work := noticeWork{}
	f.c.Events = eventHook{EventStore: db, read: func(ctx context.Context, q stateport.EventFilter) (model.EventPage, error) {
		page, err := db.Events(ctx, q)
		work.recordPage(t, q, page)
		return page, err
	}}
	f.restart(t)
	live := make([]model.LiveHold, 8)
	for i := range live {
		h := original
		h.PodUID = fmt.Sprintf("live-%d", i)
		h.Actionable = true
		live[i] = model.LiveHold{HeldNotice: h, RemainingMS: 300000}
	}
	f.holds.setLive(runID, live)
	notices := readLiveNotices(t, f, "list")
	if len(notices) != len(live) {
		t.Fatal("live holds lost", notices)
	}
	for _, h := range notices {
		if h.Guidance != "Find the cause, or release and fix in a commit." {
			t.Fatal("repeat advice lost", h)
		}
	}
	t.Logf("history=%d live=%d pages=%d decoded=%d", history, len(live), work.pages, work.decoded)
	if work.endPages != len(live) || work.historyPages != 1 {
		t.Fatal("end lookup must be one indexed read per candidate", work)
	}
	if work.pages > 2*len(live)+work.endPages+work.historyPages || work.decoded > 2*len(live) {
		t.Errorf("live read walks history: pages=%d decoded=%d", work.pages, work.decoded)
	}
	work.checkWrites(t, f, live[0], original)
}

func (work *noticeWork) recordPage(t *testing.T, q stateport.EventFilter, page model.EventPage) {
	t.Helper()
	work.pages++
	work.decoded += len(page.Events)
	if len(q.Kinds) == 1 && q.Kinds[0] == model.EventRunHoldEnded {
		work.recordEndPage(t, q)
	}
}

func (work *noticeWork) recordEndPage(t *testing.T, q stateport.EventFilter) {
	t.Helper()
	if len(q.RunIDs) != 1 || q.RunIDs[0] != runID || len(q.Repositories) != 1 || q.Repositories[0] != repository {
		t.Fatal("end lookup must stay scoped", q)
	}
	if q.Dedupe == "" {
		work.historyPages++
		if q.Limit != 32 {
			t.Fatal("ended history must be one bounded page", q)
		}
		return
	}
	work.endPages++
	if q.Limit != 1 {
		t.Fatal("end identity lookup must stay indexed", q)
	}
}

func noticeHistory(t *testing.T, original model.HeldNotice, history int) []stateport.EventWrite {
	t.Helper()
	writes := make([]stateport.EventWrite, history)
	for i := range writes {
		h := original
		h.PodUID = fmt.Sprintf("history-%d", i)
		if i%2 == 0 {
			h.Step = "unrelated"
		}
		h.HeldSince = h.HeldSince.Add(-time.Duration(i+1) * time.Second)
		body, err := json.Marshal(h)
		if err != nil {
			t.Fatal(err)
		}
		writes[i] = stateport.EventWrite{Dedupe: h.PodUID, Event: model.AgentEvent{Kind: string(model.EventRunHeld), RunID: runID, Repo: repository, At: h.HeldSince, Data: body}}
	}
	return writes
}

func (work *noticeWork) checkWrites(t *testing.T, f *fixture, live model.LiveHold, original model.HeldNotice) {
	t.Helper()
	*work = noticeWork{}
	if err := f.s.Held(t.Context(), live.HeldNotice); err != nil {
		t.Fatal(err)
	}
	if work.pages > 2 || work.decoded > 2 {
		t.Errorf("recording walks history: pages=%d decoded=%d", work.pages, work.decoded)
	}
	*work = noticeWork{}
	replay := original
	replay.OpenBy = replay.OpenBy.Add(time.Hour)
	if err := f.s.Held(t.Context(), replay); err != nil {
		t.Fatal("early identity changed after later history", err)
	}
	if work.pages > 1 || work.decoded != 1 {
		t.Errorf("identity replay walks history: pages=%d decoded=%d", work.pages, work.decoded)
	}
	work.checkUnseen(t, f, live)
}

func (work *noticeWork) checkUnseen(t *testing.T, f *fixture, live model.LiveHold) {
	t.Helper()
	*work = noticeWork{}
	unseen := live
	unseen.Step = "unseen"
	f.holds.setLive(runID, []model.LiveHold{unseen})
	notices := readLiveNotices(t, f, "list")
	if len(notices) != 1 || notices[0].Guidance != "" || work.pages > 2+work.endPages+work.historyPages || work.endPages != 1 || work.historyPages != 1 || work.decoded != 0 {
		t.Errorf("unrelated history decoded for unseen step: pages=%d decoded=%d notices=%v", work.pages, work.decoded, notices)
	}
}

func TestNoticeHistorySnapshotExcludesLateOffers(t *testing.T) {
	f, db, original := observationHoldFixture(t)
	if err := f.s.Held(t.Context(), original.HeldNotice); err != nil {
		t.Fatal(err)
	}
	live := original
	live.PodUID = "replacement"
	f.holds.setLive(runID, []model.LiveHold{live})
	inserted := false
	f.c.Events = eventHook{EventStore: db, read: func(ctx context.Context, q stateport.EventFilter) (model.EventPage, error) {
		page, err := db.Events(ctx, q)
		if !inserted {
			inserted = true
			h := original.HeldNotice
			h.PodUID = "late-offer"
			body, marshalErr := json.Marshal(h)
			if marshalErr != nil {
				t.Fatal(marshalErr)
			}
			write := stateport.EventWrite{Dedupe: "late-offer", Event: model.AgentEvent{Kind: string(model.EventRunHeld), Repo: repository, RunID: runID, At: h.HeldSince, Data: body}}
			if writeErr := db.RecordEvents(ctx, []stateport.EventWrite{write}); writeErr != nil {
				t.Fatal(writeErr)
			}
		}
		return page, err
	}}
	f.restart(t)
	first := readLiveNotices(t, f, "list")
	second := readLiveNotices(t, f, "list")
	if len(first) != 1 || first[0].Guidance != "" || len(second) != 1 || second[0].Guidance == "" {
		t.Fatal("guidance did not use one journal snapshot per lookup", first, second)
	}
}
