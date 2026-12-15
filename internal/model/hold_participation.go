package model

import (
	"fmt"
	"strings"
	"time"
)

// HoldParticipant is display attribution, never control authority or a lease.
type HoldParticipant struct {
	Actor      string     `json:"actor"`
	Label      string     `json:"label"`
	Host       string     `json:"host,omitempty"`
	Session    string     `json:"session,omitempty" schema:"-"`
	At         time.Time  `json:"at"`
	ToldAt     *time.Time `json:"told_at,omitempty"`
	EndedAt    *time.Time `json:"ended_at,omitempty"`
	ExpectS    *int64     `json:"expect_s,omitempty"`
	ExpectedAt *time.Time `json:"expected_at,omitempty"`
	Note       string     `json:"note,omitempty"`
	Working    bool       `json:"working"`
}

func (p HoldParticipant) Display() string {
	label := p.Label
	if label == "" {
		label = "agent"
	}
	if p.Host != "" {
		label += "@" + p.Host
	}
	return label
}

// HoldReason is computed from observations at read time. It starts no work.
func HoldReason(now, end time.Time, participants []HoldParticipant, waiting bool) string {
	var working, told []string
	for _, p := range participants {
		label := p.Display()
		if p.Working {
			switch {
			case p.EndedAt != nil:
				working = append(working, label+" session ended "+p.EndedAt.UTC().Format("15:04"))
			case p.ExpectedAt != nil:
				if now.After(*p.ExpectedAt) {
					working = append(working, fmt.Sprintf("%s is on it, %d min over", label, int(now.Sub(*p.ExpectedAt).Minutes())))
				} else {
					working = append(working, fmt.Sprintf("%s is on it, expects %d min", label, (*p.ExpectS+59)/60))
				}
			default:
				working = append(working, label+" is on it, last action "+holdAge(now, p.At)+" ago")
			}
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
		return "held for a fix; agent is waiting; ends " + end.UTC().Format("15:04")
	}
	return "held for a fix; no agent is waiting; ends " + end.UTC().Format("15:04")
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
	At           time.Time         `json:"at"`
	Outcome      string            `json:"outcome"`
	Participants []HoldParticipant `json:"participants"`
	Category     string            `json:"category,omitempty"`
	Reason       string            `json:"reason,omitempty"`
}
