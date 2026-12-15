package store

import (
	"reflect"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestHoldClaimAuditPersistsMultipleSessions(t *testing.T) {
	s, r := assistFixture(t)
	q := cycleIntent(r, "build", 1)
	q.Argv, q.TimeoutS = nil, 0
	q.Cycle.Operation = "claim"
	at := s.options.Clock().UTC()
	seconds := int64(60)
	q.Participant = &model.HoldParticipant{Actor: "worker", Label: "lane", Host: "box", Session: "one", At: at, ExpectS: &seconds, ExpectedAt: new(at.Add(time.Minute)), Note: "inputs"}
	cycleWriteForTest(t, s, "worker", q)
	q.Participant = &model.HoldParticipant{Actor: "worker", Label: "helper", Host: "other-box", Session: "two", At: at}
	r = cycleWriteForTest(t, s, "worker", q)
	people, err := s.HoldParticipants(t.Context(), q)
	requireOK(t, err)
	if len(people) != 2 || people[0].Label != "lane" || people[1].Host != "other-box" || people[0].ExpectS == nil || *people[0].ExpectS != 60 {
		t.Fatal(people)
	}
	path, options := s.path, s.options
	requireOK(t, s.Close())
	reopened, err := Open(t.Context(), path, options)
	requireOK(t, err)
	defer reopened.Close()
	after, err := reopened.HoldParticipants(t.Context(), q)
	requireOK(t, err)
	if !reflect.DeepEqual(people, after) {
		t.Fatal("restart lost claim metadata", after)
	}
	q.Cycle.Generation = 2
	other, err := reopened.HoldParticipants(t.Context(), q)
	requireOK(t, err)
	if len(other) != 0 {
		t.Fatal("generation leaked claims", other)
	}
	got, err := reopened.Run(t.Context(), r.ID)
	requireOK(t, err)
	if got.Assistance.Count != 1 || !got.Origin.Assisted {
		t.Fatal(got)
	}
}

func TestHoldDeliveryIsAuditOnlyAndIdempotent(t *testing.T) {
	s, r := assistFixture(t)
	q := cycleIntent(r, "build", 1)
	q.Argv, q.TimeoutS = nil, 0
	q.Cycle.Operation = "told"
	q.Participant = &model.HoldParticipant{Actor: "reader", Label: "lane", Host: "box", Session: "one", At: s.options.Clock().UTC()}
	for range 2 {
		requireOK(t, s.TellHold(t.Context(), stateport.Action{Actor: "reader"}, q))
	}
	got, err := s.Run(t.Context(), r.ID)
	requireOK(t, err)
	if got.Revision != r.Revision || got.Origin.Assisted || got.Assistance.Count != 0 {
		t.Fatal("telling an agent changed the run", got)
	}
	var n int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM audit WHERE resource_id=? AND action='run.assist'`, r.ID).Scan(&n))
	if n != 1 {
		t.Fatal("delivery duplicated", n)
	}
	people, err := s.HoldParticipants(t.Context(), q)
	requireOK(t, err)
	if len(people) != 1 || people[0].Working || people[0].ToldAt == nil {
		t.Fatal(people)
	}
}

// A caller without a lease session stores no session key; its receipt is still one row.
func TestHoldDeliveryWithoutSessionIsIdempotent(t *testing.T) {
	s, r := assistFixture(t)
	q := cycleIntent(r, "build", 1)
	q.Argv, q.TimeoutS = nil, 0
	q.Cycle.Operation = "told"
	q.Participant = &model.HoldParticipant{Actor: "reader", At: s.options.Clock().UTC()}
	for range 3 {
		requireOK(t, s.TellHold(t.Context(), stateport.Action{Actor: "reader"}, q))
	}
	var n int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM audit WHERE resource_id=? AND action='run.assist'`, r.ID).Scan(&n))
	if n != 1 {
		t.Fatal("delivery without a session duplicated", n)
	}
	q.Participant.Session = "one"
	requireOK(t, s.TellHold(t.Context(), stateport.Action{Actor: "reader"}, q))
	people, err := s.HoldParticipants(t.Context(), q)
	requireOK(t, err)
	if len(people) != 2 || people[0].ToldAt == nil || people[1].ToldAt == nil {
		t.Fatal("a session and a session-less caller are two receipts", people)
	}
}
