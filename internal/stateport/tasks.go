package stateport

import (
	"context"
	"encoding/json"
	"time"
)

// ObservationRecord is private continuation data, never an execution record.
type ObservationRecord struct {
	ID, Owner, Tool, Repo, Target, Status string
	Session                               string `json:",omitempty"`
	Revision                              int64
	Created, Updated, Deadline, Expires   time.Time
	State                                 json.RawMessage
	Result                                json.RawMessage `json:",omitempty"`
	Error                                 json.RawMessage
}

type ObservationStore interface {
	ActiveHoldObservations(context.Context, time.Time) ([]ObservationRecord, error)
	InsertObservation(context.Context, ObservationRecord) error
	Observation(context.Context, string, string) (ObservationRecord, error)
	PredecessorObservation(context.Context, string, string) (ObservationRecord, error)
	OverdueObservations(context.Context, string, time.Time) ([]ObservationRecord, error)
	SaveObservation(context.Context, ObservationRecord, int64) (bool, error)
}
