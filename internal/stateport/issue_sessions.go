package stateport

import (
	"context"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/model"
)

const IssueSessionLimit = 1024

// IssueSessionRecord retains a transport generation across server restarts.
// A reclaimed record gets a new Ref; an absent Ref always observes as ended.
type IssueSessionRecord struct {
	// BridgeSession retains shutdown ownership when calls name a conversation.
	BridgeSession string `json:",omitempty"`
	Ref           string
	Actor         actor.Actor
	Credential    string
	Label         model.IssueSession
	Vendor        string
	Ended         *time.Time
	Last          time.Time
	// ActiveThrough bounds activity coalesced after Last without another write.
	ActiveThrough time.Time
}

// IdleEnd conservatively covers accepted activity within a saved window.
func (v IssueSessionRecord) IdleEnd() time.Time {
	last := v.Last
	if v.ActiveThrough.After(last) {
		last = v.ActiveThrough
	}
	return last.Add(model.IssueLeaseDuration)
}

// IssueSessions persists bounded transport state without issue edits or events.
type IssueSessions interface {
	LoadIssueSessions(context.Context) (map[string]IssueSessionRecord, error)
	SaveIssueSession(context.Context, string, IssueSessionRecord, []string) error
}
