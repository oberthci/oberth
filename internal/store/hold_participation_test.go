package store

import (
	"fmt"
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

func TestHoldAuditKeepsUnlabelledExecSeparate(t *testing.T) {
	s, r := assistFixture(t)
	q := cycleIntent(r, "build", 1)
	at := s.options.Clock().UTC()
	actor := stateport.Action{Actor: "worker"}
	participant := model.HoldParticipant{Actor: actor.Actor, Host: "box", At: at}
	q.Participant = &participant
	q.Cycle.Operation = "told"
	participant.ToldVia = []string{model.HoldToldWait}
	for _, label := range []string{"lane", "helper"} {
		participant.Label = label
		requireOK(t, s.TellHold(t.Context(), actor, q))
	}
	q.Cycle.Operation = "exec"
	participant.Label, participant.ToldVia, participant.At = "", nil, at.Add(time.Second)
	cycleWriteForTest(t, s, actor.Actor, q)
	people, err := s.HoldParticipants(t.Context(), q)
	requireOK(t, err)
	if len(people) != 3 {
		t.Fatal("hold receipts merged different participants", people)
	}
	for i, label := range []string{"lane", "helper"} {
		p := people[i]
		if p.Label != label || p.ToldAt == nil || p.Working || len(p.Actions) != 0 {
			t.Fatal("labelled wait inherited another participant's action", p)
		}
	}
	p := people[2]
	if !stateport.SameHoldParticipantReceipt(p, participant) || !p.Working || !p.Actions["exec"].Equal(participant.At) {
		t.Fatal("unlabelled exec lost its attribution", p)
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
	if len(people) != 1 || people[0].ToldAt == nil {
		t.Fatal("delivery receipts merge by participant identity", people)
	}
}

func TestHoldRecordFirstActionTimesSurviveRestart(t *testing.T) {
	s, r := assistFixture(t)
	q := cycleIntent(r, "build", 1)
	q.Argv, q.TimeoutS, q.Cycle.Operation = nil, 0, "claim"
	at := s.options.Clock().UTC()
	p := model.HoldParticipant{Actor: "worker", Label: "lane", Host: "box", Session: "one", At: at}
	q.Participant = &p
	for i := range 3 {
		p.At = at.Add(time.Duration(i) * time.Minute)
		p.ExpectS = new(int64(60 + i))
		p.ExpectedAt = new(p.At.Add(time.Minute))
		cycleWriteForTest(t, s, "worker", q)
	}
	path, options := s.path, s.options
	requireOK(t, s.Close())
	reopened, err := Open(t.Context(), path, options)
	requireOK(t, err)
	defer reopened.Close()
	people, err := reopened.HoldParticipants(t.Context(), q)
	requireOK(t, err)
	if len(people) != 1 || !people[0].Actions["claimed"].Equal(at) || !people[0].At.Equal(p.At) || *people[0].ExpectS != 62 {
		t.Fatal(people)
	}
	q.Cycle.Generation = 2
	people, err = reopened.HoldParticipants(t.Context(), q)
	requireOK(t, err)
	if len(people) != 0 {
		t.Fatal("actions leaked into another generation", people)
	}
}

func TestHoldRecordParticipantGroupBound(t *testing.T) {
	s, r := assistFixture(t)
	q := cycleIntent(r, "build", 1)
	q.Argv, q.TimeoutS, q.Cycle.Operation = nil, 0, "looked"
	q.Participant = &model.HoldParticipant{Actor: "reader", At: s.options.Clock().UTC()}
	for i := range 1024 {
		q.Participant.Session = fmt.Sprint("session-", i)
		requireOK(t, s.TellHold(t.Context(), stateport.Action{Actor: "reader"}, q))
	}
	people, err := s.HoldParticipants(t.Context(), q)
	requireOK(t, err)
	if len(people) != 1 {
		t.Fatal(len(people))
	}
	q.Participant.Session = "one-too-many"
	requireOK(t, s.TellHold(t.Context(), stateport.Action{Actor: "reader"}, q))
	if _, err = s.HoldParticipants(t.Context(), q); err == nil {
		t.Fatal("over-capacity history returned partial participants")
	}
}
