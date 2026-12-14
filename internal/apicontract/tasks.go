package apicontract

import (
	"context"
	"encoding/json"
	"time"
)

const TasksExtension = "io.modelcontextprotocol/tasks"

const TaskPollInterval = time.Second

// Task describes an observation, independently of the CI lifetime and verdict.
type Task struct {
	TaskID         string          `json:"taskId"`
	Status         string          `json:"status"`
	StatusMessage  string          `json:"statusMessage,omitempty"`
	CreatedAt      time.Time       `json:"createdAt"`
	LastUpdatedAt  time.Time       `json:"lastUpdatedAt"`
	TTLMS          int64           `json:"ttlMs"`
	PollIntervalMS int64           `json:"pollIntervalMs"`
	Result         json.RawMessage `json:"result,omitempty"`
	Error          json.RawMessage `json:"error,omitempty"`
}

// Observations stores no executable work. All methods recheck live authority.
type Observations interface {
	CreateTask(context.Context, Caller, string, json.RawMessage) (Task, error)
	ReadTask(context.Context, Caller, string, bool) (Task, error)
	WaitTask(context.Context, Caller, string) (Task, error)
}

func (r MCPRequest) SupportsTasks() bool {
	var caps struct {
		Extensions map[string]json.RawMessage `json:"extensions"`
	}
	if json.Unmarshal(r.Metadata().Meta[ClientCapabilitiesMeta], &caps) != nil {
		return false
	}
	value, ok := caps.Extensions[TasksExtension]
	var object map[string]json.RawMessage
	return ok && json.Unmarshal(value, &object) == nil && object != nil
}
