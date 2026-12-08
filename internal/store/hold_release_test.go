package store

import (
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestHoldReleaseIntentRetryAndAcknowledgement(t *testing.T) {
	for _, pickup := range []bool{false, true} {
		t.Run(map[bool]string{false: "untouched", true: "picked-up"}[pickup], func(t *testing.T) {
			checkHoldReleaseIntent(t, pickup)
		})
	}
}

func checkHoldReleaseIntent(t *testing.T, pickup bool) {
	t.Helper()
	s, r := assistFixture(t)
	q := cycleIntent(r, "build", 1)
	if pickup {
		r = cycleWriteForTest(t, s, "operator", q)
	}
	q.Revision, q.Cycle.Operation, q.Argv, q.TimeoutS = r.Revision, "abandon", nil, 0
	q.Category = "infra"
	r = cycleWriteForTest(t, s, "operator", q)
	state, err := s.HoldRelease(t.Context(), q)
	requireOK(t, err)
	if state != "pending" {
		t.Fatal("intent was treated as complete", state)
	}
	head := independentHead(t, s.readers)
	q.Revision, q.Category = r.Revision, "other"
	requireOK(t, s.Assist(t.Context(), stateport.Action{Actor: "other-operator"}, q))
	again, err := s.Run(t.Context(), r.ID)
	requireOK(t, err)
	if again.Revision != r.Revision || head != independentHead(t, s.readers) {
		t.Fatal("retry duplicated intent", again.Revision, r.Revision)
	}
	requireOK(t, s.Close())
	s, err = Open(t.Context(), s.path, testOptions())
	requireOK(t, err)
	defer s.Close()
	state, err = s.HoldRelease(t.Context(), q)
	requireOK(t, err)
	if state != "pending" {
		t.Fatal("reopen lost pending release", state)
	}
	ack := q
	change := *q.Cycle
	change.Operation = "abandon_ack"
	ack.Cycle = &change
	r = cycleWriteForTest(t, s, "other-operator", ack)
	state, err = s.HoldRelease(t.Context(), q)
	requireOK(t, err)
	if state != "released" {
		t.Fatal("acknowledgement lost", state)
	}
	q.Revision = r.Revision
	err = s.Assist(t.Context(), stateport.Action{Actor: "operator"}, q)
	if publicerr.Classify(err).Reason() != "hold already released" {
		t.Fatal("duplicate lost specific refusal", err)
	}
	ack.Revision = r.Revision
	head = independentHead(t, s.readers)
	requireOK(t, s.Assist(t.Context(), stateport.Action{Actor: "operator"}, ack))
	if independentHead(t, s.readers) != head {
		t.Fatal("acknowledgement was not idempotent")
	}
	checkHoldReleaseIdentityIsolation(t, s, q)

}

func checkHoldReleaseIdentityIsolation(t *testing.T, s *Store, q stateport.HoldAction) {
	t.Helper()
	// A previous generation/Pod/workflow never authorizes another release.
	for _, identity := range []string{"generation", "pod", "workflow"} {
		other := q
		c := *q.Cycle
		other.Cycle = &c
		switch identity {
		case "generation":
			c.Generation++
		case "pod":
			other.PodUID += "-other"
		case "workflow":
			c.NativeUID += "-other"
		}
		state, err := s.HoldRelease(t.Context(), other)
		requireOK(t, err)
		if state != "" {
			t.Fatal("release crossed native identity", identity, state)
		}
	}
}

func TestHoldReleaseRetryClosesPickupAfterIntent(t *testing.T) {
	s, r := assistFixture(t)
	q := cycleIntent(r, "build", 1)
	q.Cycle.Operation, q.Argv, q.TimeoutS = "abandon", nil, 0
	q.Category = "infra"
	r = cycleWriteForTest(t, s, "operator", q)
	q.Revision, q.Cycle.Operation = r.Revision, "pickup"
	r = cycleWriteForTest(t, s, "reader", q)
	q.Revision, q.Cycle.Operation = r.Revision, "abandon"
	r = cycleWriteForTest(t, s, "operator", q)
	if len(r.Assistance.Cycles) != 1 || r.Assistance.Cycles[0].Outcome != "abandoned" {
		t.Fatal("release retry left the pickup cycle open", r.Assistance)
	}
}
