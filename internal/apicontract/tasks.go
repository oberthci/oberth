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
	Operation      string          `json:"-"`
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

// TaskWaiter lets the HTTP owner distinguish idle waiting from evaluation.
// A false result ends only the wait; it does not cancel the durable Task.
type TaskWaiter func(context.Context, <-chan struct{}, <-chan struct{}) bool

type taskWaitKey struct{}

func WithTaskWaiter(ctx context.Context, wait TaskWaiter) context.Context {
	return context.WithValue(ctx, taskWaitKey{}, wait)
}

func WaitTaskChange(ctx context.Context, changed, stopped <-chan struct{}) bool {
	if wait, ok := ctx.Value(taskWaitKey{}).(TaskWaiter); ok {
		return wait(ctx, changed, stopped)
	}
	select {
	case <-changed:
		return ctx.Err() == nil
	case <-stopped:
		return false
	case <-ctx.Done():
		return false
	}
}
