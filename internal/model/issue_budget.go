package model

import (
	"encoding/json"

	"github.com/oberthci/oberth/internal/publicerr"
)

// IssueBytes bounds authored content, including retained source history.
// Operational leases and read-only evidence have a separate response allowance.
const IssueBytes = 128 << 10

// CheckIssueBudget checks authored content before an edit is committed.
func CheckIssueBudget(v Issue) error {
	raw, err := json.Marshal(v.Content())
	if err != nil {
		return err
	}
	if len(raw) > IssueBytes {
		return publicerr.New(publicerr.InvalidInput, "The complete issue would exceed 131072 bytes.", "Shorten the title or body before retrying; retained source history is never removed.", nil)
	}
	return nil
}

// Content is the authored record; operational leases have their own storage.
func (v Issue) Content() Issue {
	v.Next = nil
	v.Lock, v.LastWorker = nil, nil
	v.View, v.ClosedBy = "", ""
	v.RunLive = false
	v.RunID, v.RunAgent, v.Agent, v.Host = "", "", "", ""
	v.LeaseExpiresAt, v.IdleSince = nil, nil
	v.LeaseSeconds, v.WorkedSeconds = 0, 0
	return v
}
