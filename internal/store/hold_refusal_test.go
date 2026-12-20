package store

import (
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestHoldRefusalFoldWindowAndTuple(t *testing.T) {
	s, r := assistFixture(t)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	head := independentHead(t, s.readers)
	q := stateport.HoldRefusal{RunID: r.ID, Step: "build", Reason: "hold pod changed"}
	a := stateport.Action{Actor: "operator"}
	requireOK(t, s.RefuseHold(t.Context(), a, q))
	now = now.Add(59 * time.Second)
	requireOK(t, s.RefuseHold(t.Context(), a, q))
	if independentHead(t, s.readers).ID != head.ID+1 {
		t.Fatal("repeat under 60 seconds wrote an audit")
	}
	now = now.Add(time.Second)
	requireOK(t, s.RefuseHold(t.Context(), a, q))
	requireOK(t, s.RefuseHold(t.Context(), stateport.Action{Actor: "other"}, q))
	q.Step = "test"
	requireOK(t, s.RefuseHold(t.Context(), a, q))
	q.Reason = "hold generation changed"
	requireOK(t, s.RefuseHold(t.Context(), a, q))
	q.RunID = "seed"
	requireOK(t, s.RefuseHold(t.Context(), a, q))
	if independentHead(t, s.readers).ID != head.ID+6 {
		t.Fatal("fold window or tuple collapsed distinct refusals")
	}
	after, err := s.Run(t.Context(), r.ID)
	requireOK(t, err)
	if !reflect.DeepEqual(r, after) {
		t.Fatal("folding changed run state")
	}
}

func TestHoldRefusalConcurrentRepeatsAndBounds(t *testing.T) {
	s, r := assistFixture(t)
	head := independentHead(t, s.readers)
	q := stateport.HoldRefusal{RunID: r.ID, Step: "build", Reason: "hold pod changed"}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if err := s.RefuseHold(t.Context(), stateport.Action{Actor: "operator"}, q); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if independentHead(t, s.readers).ID != head.ID+1 {
		t.Fatal("concurrent repeats wrote multiple audits")
	}
	for _, bad := range []stateport.HoldRefusal{
		{RunID: r.ID, Reason: strings.Repeat("x", 41)},
		{RunID: r.ID, Reason: "hold\u0085gone"},
		{RunID: r.ID, Reason: "hold\tgone"},
		{RunID: r.ID, Reason: "hold gone", Step: strings.Repeat("x", 201)},
		{RunID: r.ID, Reason: "hold gone", Step: "build\x00"},
	} {
		if err := s.RefuseHold(t.Context(), stateport.Action{Actor: "operator"}, bad); err == nil {
			t.Fatal("unbounded audit accepted", bad)
		}
	}
	if independentHead(t, s.readers).ID != head.ID+1 {
		t.Fatal("invalid text changed audit head")
	}
}

func TestAcceptedHoldRefusalAlsoFoldsRepeats(t *testing.T) {
	s, r := assistFixture(t)
	q := cycleIntent(r, "build", 1)
	q.Argv, q.TimeoutS = nil, 0
	q.Cycle.Operation = "reserve"
	r = cycleWriteForTest(t, s, "operator", q)
	q.Revision = r.Revision
	q.Cycle.Operation = "resume_refused"
	q.RefusalReason = "hold pod changed"
	r = cycleWriteForTest(t, s, "operator", q)
	head := independentHead(t, s.readers)
	q.Revision = r.Revision
	requireOK(t, s.Assist(t.Context(), stateport.Action{Actor: "operator"}, q))
	after, err := s.Run(t.Context(), r.ID)
	requireOK(t, err)
	if independentHead(t, s.readers) != head || !reflect.DeepEqual(r, after) {
		t.Fatal("accepted refusal repeat wrote audit or revision")
	}
}

func TestHoldRefusalFoldKeepsDistinctInspections(t *testing.T) {
	s, r := assistFixture(t)
	a := stateport.Action{Actor: "operator"}
	intent := cycleIntent(r, "build", 1)
	for _, id := range []string{"inspect-1", "inspect-2"} {
		intent.Revision = r.Revision
		intent.Cycle.ExecID = id
		r = cycleWriteForTest(t, s, a.Actor, intent)
	}
	head := independentHead(t, s.readers)
	q := stateport.HoldRefusal{
		RunID: r.ID, Step: intent.Step, Reason: "source inspection is still running",
		NodeID: intent.NodeID, PodUID: intent.PodUID, NativeUID: intent.Cycle.NativeUID, Generation: 1,
	}
	requireOK(t, s.RefuseHold(t.Context(), a, q))
	for _, id := range []string{"inspect-1", "inspect-1", "inspect-2"} {
		q.ExecID = id
		requireOK(t, s.RefuseHold(t.Context(), a, q))
	}
	if got := independentHead(t, s.readers); got.ID != head.ID+3 {
		t.Fatal("folding discarded an individual inspection refusal", got)
	}
	_, banner, err := s.AssistBanner(t.Context(), intent)
	requireOK(t, err)
	if strings.Count(banner, "-> refused: "+q.Reason+"\n") != 2 {
		t.Fatal("banner lost the stored refusals", banner)
	}
}
