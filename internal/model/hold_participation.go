package model

import (
	"cmp"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	HoldToldChannel = "channel"
	HoldToldWait    = "wait"
)

// HoldParticipant is display attribution, never control authority or a lease.
type HoldParticipant struct {
	ClientName string               `json:"client_name,omitempty"`
	Actor      string               `json:"actor"`
	Label      string               `json:"label"`
	Host       string               `json:"host,omitempty"`
	Session    string               `json:"session,omitempty" schema:"-"`
	At         time.Time            `json:"at,omitzero"`
	ToldAt     *time.Time           `json:"told_at,omitempty"`
	ToldVia    []string             `json:"told_via,omitempty"`
	EndedAt    *time.Time           `json:"ended_at,omitempty"`
	ExpectS    *int64               `json:"expect_s,omitempty"`
	ExpectedAt *time.Time           `json:"expected_at,omitempty"`
	Note       string               `json:"note,omitempty"`
	Working    bool                 `json:"working"`
	Actions    map[string]time.Time `json:"actions,omitempty"`
}

// ValidHoldClientName validates the optional client attribution stored with a hold action.
func ValidHoldClientName(name string) bool {
	return len(name) <= 64 && utf8.ValidString(name) && strings.IndexFunc(name, unicode.IsControl) < 0
}

func (p HoldParticipant) Display() string {
	label := p.label()
	if p.Host != "" {
		label += "@" + p.Host
	}
	return label
}

func (p HoldParticipant) label() string {
	return cmp.Or(p.Label, "agent")
}

// HoldReason is computed from observations at read time. It starts no work.
func HoldReason(now, end time.Time, participants []HoldParticipant, waiting bool) string {
	var working, told []string
	seen := map[string]int{}
	for _, p := range participants {
		label := p.label()
		// The host stays in participants; a repeated label shows its place there.
		if seen[label]++; seen[label] > 1 {
			label = fmt.Sprintf("%s (%d)", label, seen[label])
		}
		if p.Working {
			working = append(working, p.workingReason(now, label))
		} else if _, looked := p.Actions["looked"]; looked {
			text := label + " looked " + holdAge(now, p.At) + " ago"
			if p.EndedAt != nil {
				text = label + " looked; session ended " + p.EndedAt.UTC().Format("15:04")
			}
			working = append(working, text)
		} else if p.ToldAt != nil {
			told = append(told, "told "+label+" "+holdAge(now, *p.ToldAt)+" ago")
		}
	}
	if len(working) > 0 {
		return strings.Join(working, "; ")
	}
	if len(told) > 0 {
		return strings.Join(told, "; ")
	}
	if waiting {
		return fmt.Sprintf(reasonHoldWaiting, end.UTC().Format("15:04"))
	}
	return fmt.Sprintf(reasonHoldUnwatched, end.UTC().Format("15:04"))
}

func (p HoldParticipant) workingReason(now time.Time, label string) string {
	switch {
	case p.EndedAt != nil:
		return label + " session ended " + p.EndedAt.UTC().Format("15:04")
	case p.ExpectedAt != nil:
		if now.After(*p.ExpectedAt) {
			return fmt.Sprintf("%s is on it, %d min over", label, int(now.Sub(*p.ExpectedAt).Minutes()))
		}
		return fmt.Sprintf("%s is on it, expects %d min", label, (*p.ExpectS+59)/60)
	default:
		return label + " is on it, last action " + holdAge(now, p.At) + " ago"
	}
}

func holdAge(now, at time.Time) string {
	age := max(time.Duration(0), now.Sub(at))
	if age < time.Minute {
		return fmt.Sprintf("%ds", int(age.Seconds()))
	}
	return fmt.Sprintf("%d min", int(age.Minutes()))
}

// HoldEnd is an immutable observation of one hold ending, not a run verdict.
type HoldEnd struct {
	HeldNotice
	At               time.Time         `json:"at,omitzero"`
	SecondsAfterOpen *int64            `json:"seconds_after_open,omitempty"`
	Outcome          string            `json:"outcome"`
	ExitCode         *int              `json:"exit_code,omitempty"`
	Participants     []HoldParticipant `json:"participants"`
	// RefusalCount covers all history; Refusals is the latest suffix fitting the event.
	RefusalCount int           `json:"refusal_count,omitempty"`
	Refusals     []HoldRefusal `json:"refusals,omitempty"`
	Category     string        `json:"category,omitempty"`
	Reason       string        `json:"reason,omitempty"`
	// Answered stays in the journal: no reader is shown it.
	Answered *HoldCaller `json:"answered,omitempty" schema:"-"`
}

// HoldCaller names the helper whose resume was acknowledged with this end.
// Participants cannot: a refused attempt is in them too, and a caller without
// a label shares the row of a labelled helper on the same host.
type HoldCaller struct {
	Actor string `json:"actor"`
	Label string `json:"label,omitempty"`
	Host  string `json:"host,omitempty"`
}

// Is compares the hosts only when both are known.
func (c HoldCaller) Is(other HoldCaller) bool {
	return c.Actor != "" && c.Actor == other.Actor && c.Label == other.Label &&
		(c.Host == "" || other.Host == "" || c.Host == other.Host)
}
