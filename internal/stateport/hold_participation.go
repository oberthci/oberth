package stateport

import (
	"context"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/oberthci/oberth/internal/model"
)

func ValidHoldParticipant(p model.HoldParticipant) bool {
	return model.ValidHoldClientName(p.ClientName) && (model.IssueSession{Agent: p.Label, Host: p.Host}).Valid() && len(p.Session) <= 128 && p.Actor != "" && !p.At.IsZero() && (p.ExpectS == nil || *p.ExpectS >= 0) && utf8.ValidString(p.Note) && utf8.RuneCountInString(p.Note) <= 80 && strings.IndexFunc(p.Note, unicode.IsControl) < 0
}

type holdParticipantKey struct{}

func WithHoldParticipant(ctx context.Context, p model.HoldParticipant) context.Context {
	return context.WithValue(ctx, holdParticipantKey{}, p)
}

func HoldParticipant(ctx context.Context) model.HoldParticipant {
	p, _ := ctx.Value(holdParticipantKey{}).(model.HoldParticipant)
	return p
}

// MergeHoldParticipant keeps the latest action and the latest explicit estimate
// separately, so a later inspection does not erase the agent's estimate.
func MergeHoldParticipant(people []model.HoldParticipant, p model.HoldParticipant, op string) []model.HoldParticipant {
	if op != "told" && holdParticipantAction(op) == "" {
		return people
	}
	index := holdParticipantIndex(people, p)
	if index < 0 {
		people = append(people, model.HoldParticipant{Actor: p.Actor, Label: p.Label, Host: p.Host, Session: p.Session})
		index = len(people) - 1
	}
	old := &people[index]
	mergeHoldAttribution(old, p)
	if op == "told" {
		mergeHoldDelivery(old, p)
		return people
	}
	action := holdParticipantAction(op)
	if action == "" {
		return people
	}
	recordHoldAction(old, action, p.At)
	if old.At.IsZero() || !p.At.Before(old.At) {
		old.At, old.Session = p.At, p.Session
	}
	switch action {
	case "claimed", "exec", "patched", "resumed":
		old.Working = true
	}
	if op == "claim" {
		old.ExpectS, old.ExpectedAt, old.Note = p.ExpectS, p.ExpectedAt, p.Note
	}
	return people
}

func mergeHoldDelivery(old *model.HoldParticipant, p model.HoldParticipant) {
	if old.ToldAt == nil || p.At.Before(*old.ToldAt) {
		old.ToldAt = new(p.At)
	}
	for _, via := range p.ToldVia {
		if !slices.Contains(old.ToldVia, via) {
			old.ToldVia = append(old.ToldVia, via)
		}
	}
	slices.Sort(old.ToldVia)
}

// holdParticipantAction names the observation, without inferring a repair.
func holdParticipantAction(op string) string {
	switch op {
	case "pickup", "looked":
		return "looked"
	case "claim":
		return "claimed"
	case "exec":
		return "exec"
	case "checkpoint":
		return "patched"
	case "resume":
		return "resumed"
	case "abandon", "abandon_ack":
		return "released"
	}
	return ""
}

func ObserveHoldSessions(ctx context.Context, people []model.HoldParticipant) {
	for i := range people {
		lock := model.IssueLock{SessionRef: people[i].Session}
		ObserveIssueSession(ctx, &lock)
		people[i].EndedAt = lock.EndedAt
	}
}

func recordHoldAction(p *model.HoldParticipant, action string, at time.Time) {
	if p.Actions == nil {
		p.Actions = map[string]time.Time{}
	}
	if first, ok := p.Actions[action]; !ok || at.Before(first) {
		p.Actions[action] = at
	}
}

// ValidHoldObservation admits only participant delivery or inspection receipts.
func ValidHoldObservation(q HoldAction, identity string) bool {
	if q.Participant == nil || !ValidHoldParticipant(*q.Participant) || q.Cycle == nil || q.Participant.Actor != identity {
		return false
	}
	if via := q.Participant.ToldVia; len(via) != 0 {
		return q.Cycle.Operation == "told" && len(via) == 1 && validHoldDelivery(via[0], q.Delivery)
	}
	switch q.Delivery {
	case "wait", "notice", "channel":
		return q.Cycle.Operation == "told"
	case "":
		return q.Cycle.Operation == "told" || q.Cycle.Operation == "looked"
	}
	return false
}

// A bridge reply can tell the agent via channel before its host push is acknowledged.
func validHoldDelivery(via, delivery string) bool {
	switch via {
	case model.HoldToldChannel:
		return delivery == "" || delivery == model.HoldToldChannel || delivery == "notice"
	case model.HoldToldWait, "notice":
		return delivery == "" || delivery == via
	}
	return false
}

func holdParticipantIndex(people []model.HoldParticipant, p model.HoldParticipant) int {
	index := slices.IndexFunc(people, func(old model.HoldParticipant) bool {
		return old.Actor == p.Actor && old.Host == p.Host && old.Label == p.Label
	})
	if index < 0 {
		index = slices.IndexFunc(people, func(old model.HoldParticipant) bool {
			return old.Actor == p.Actor && old.Host == p.Host && (old.Label == "" || p.Label == "")
		})
	}
	return index
}

func mergeHoldAttribution(old *model.HoldParticipant, p model.HoldParticipant) {
	if old.Label == "" {
		old.Label = p.Label
	}
	if old.Session == "" {
		old.Session = p.Session
	}
}

// SameHoldParticipantReceipt retains attribution and session lifecycle separately.
func SameHoldParticipantReceipt(a, b model.HoldParticipant) bool {
	return a.Actor == b.Actor && a.Label == b.Label && a.Host == b.Host && a.Session == b.Session
}
