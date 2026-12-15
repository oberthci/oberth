package stateport

import (
	"context"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/oberthci/oberth/internal/model"
)

func ValidHoldParticipant(p model.HoldParticipant) bool {
	return (model.IssueSession{Agent: p.Label, Host: p.Host}).Valid() && len(p.Session) <= 128 && p.Actor != "" && !p.At.IsZero() && (p.ExpectS == nil || *p.ExpectS >= 0) && utf8.ValidString(p.Note) && utf8.RuneCountInString(p.Note) <= 80 && strings.IndexFunc(p.Note, unicode.IsControl) < 0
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
	index := slices.IndexFunc(people, func(old model.HoldParticipant) bool { return old.Actor == p.Actor && old.Session == p.Session })
	if index < 0 {
		people = append(people, model.HoldParticipant{Actor: p.Actor, Label: p.Label, Host: p.Host, Session: p.Session})
		index = len(people) - 1
	}
	old := &people[index]
	if op == "told" {
		if old.ToldAt == nil || p.At.Before(*old.ToldAt) {
			old.ToldAt = new(p.At)
		}
		return people
	}
	if old.At.IsZero() || !p.At.Before(old.At) {
		old.At, old.Label, old.Host = p.At, p.Label, p.Host
	}
	old.Working = true
	if op == "claim" {
		old.ExpectS, old.ExpectedAt, old.Note = p.ExpectS, p.ExpectedAt, p.Note
	}
	return people
}

func ObserveHoldSessions(ctx context.Context, people []model.HoldParticipant) {
	for i := range people {
		lock := model.IssueLock{SessionRef: people[i].Session}
		ObserveIssueSession(ctx, &lock)
		people[i].EndedAt = lock.EndedAt
	}
}
