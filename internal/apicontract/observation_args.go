package apicontract

import "github.com/oberthci/oberth/internal/model"

type AuditListArgs struct {
	Action string `json:"action,omitempty" desc:"Lifecycle operation or repair action." sensitive:"false" position:"0"`
	Actor  string `json:"actor,omitempty" desc:"Select the authorized public action initiator." sensitive:"false" position:"0"`
	Before int64  `json:"before,omitempty" desc:"Older-page record-ID cursor from the reply." min:"0" sensitive:"false" position:"0"`
	Limit  int    `json:"limit,omitempty" desc:"Page size; continue with returned cursor." min:"1" max:"200" sensitive:"false" position:"0"`
	Repo   string `json:"repo,omitempty" desc:"Visible repo: bare or canonical name." format:"repo" sensitive:"false" position:"0"`
	Since  string `json:"since,omitempty" desc:"Beginning of the audit history window." sensitive:"false" position:"0"`
	Until  string `json:"until,omitempty" desc:"End of the audit history window." sensitive:"false" position:"0"`
}

// ChannelHoldReceipt identifies a hold event emitted to a channel host.
type ChannelHoldReceipt struct {
	ID    int64  `json:"id" desc:"Journal ID of the emitted hold event."`
	RunID string `json:"run_id" desc:"Run ID from that emitted event."`
}

type EventsWaitArgs struct {
	ChannelHoldReceipts []ChannelHoldReceipt `json:"channel_hold_receipts,omitempty" desc:"Own held events emitted by the channel bridge." maxItems:"200" sensitive:"false" position:"0"`
	AfterID             *int64               `json:"after_id,omitempty" desc:"Resume using next_after_id, including empty replies." min:"0" sensitive:"false" position:"0"`
	Snapshot            bool                 `json:"snapshot,omitempty" desc:"Return now; own:true without after_id adds holds." sensitive:"false" position:"0"`
	Kinds               []string             `json:"kinds,omitempty" desc:"Kinds, including issue.updated, issue.leased and issue.released; empty selects all." maxItems:"32" sensitive:"false" position:"0"`
	Limit               int                  `json:"limit,omitempty" desc:"Page size; continue with returned cursor." min:"1" max:"200" default:"100" sensitive:"false" position:"0"`
	Own                 bool                 `json:"own,omitempty" desc:"Only observations by the authenticated identity." sensitive:"false" position:"0"`
	RefsGlob            []string             `json:"refs_glob,omitempty" desc:"Reference globs; stars never cross slashes." maxItems:"32" sensitive:"false" position:"0"`
	Repos               []string             `json:"repos,omitempty" desc:"Select these repositories within credential scope." maxItems:"32" format:"repos" sensitive:"false" position:"0"`
	RunIDs              []string             `json:"run_ids,omitempty" desc:"Exact runs or unambiguous visible prefixes." maxItems:"32" sensitive:"false" position:"0"`
	TimeoutS            int                  `json:"timeout_s,omitempty" desc:"Task default/max 86400 seconds; blocking default/max 600." min:"0" max:"86400" default:"600" timeout:"true" sensitive:"false" position:"0"`
}

type ScheduleListArgs struct {
	Repo string `json:"repo,omitempty" desc:"Visible repo: bare or canonical name." format:"repo" sensitive:"false" position:"0"`
}

type SchedulePauseArgs struct {
	Entry  string `json:"entry,omitempty" desc:"Authored schedule entry in the repo." required:"true" sensitive:"false" position:"0"`
	Reason string `json:"reason,omitempty" desc:"Why, for the audit log." sensitive:"false" position:"0"`
	Repo   string `json:"repo,omitempty" desc:"Visible repo: bare or canonical name." required:"true" format:"repo" sensitive:"false" position:"0"`
}

type ScheduleResumeArgs struct {
	Entry  string `json:"entry,omitempty" desc:"Authored schedule entry in the repo." required:"true" sensitive:"false" position:"0"`
	Repo   string `json:"repo,omitempty" desc:"Visible repo: bare or canonical name." required:"true" format:"repo" sensitive:"false" position:"0"`
	Reason string `json:"reason,omitempty" desc:"Why, for the audit log." sensitive:"false" position:"0"`
}

type ScheduleTriggerArgs struct {
	Entry  string `json:"entry,omitempty" desc:"Authored schedule entry in the repo." required:"true" sensitive:"false" position:"0"`
	Force  bool   `json:"force,omitempty" desc:"Confirm override; grants no additional authority." sensitive:"false" position:"0"`
	Repo   string `json:"repo,omitempty" desc:"Visible repo: bare or canonical name." required:"true" format:"repo" sensitive:"false" position:"0"`
	Reason string `json:"reason,omitempty" desc:"Why, for the audit log." sensitive:"false" position:"0"`
}

type SyncStatusArgs struct {
	Lock string `json:"lock,omitempty" desc:"Select a synchronization key; omit for all." sensitive:"false" position:"0"`
}

type SystemStatusArgs struct {
}

func (v EventsWaitArgs) timeoutResult() EventResult {
	page := model.EventPage{Events: []model.AgentEvent{}}
	if v.AfterID != nil {
		page.NextAfterID = *v.AfterID
	}
	return EventResult{EventPage: page, TimedOut: true}
}
