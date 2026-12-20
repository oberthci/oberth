package fake

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
)

// Observations adapts read handlers to the Task wire in transport fixtures.
// Persistence, cutoffs, quotas and journal ordering use real-store service tests.
type Observations struct {
	bindings apicontract.Bindings
	now      func() time.Time
	nonce    func() string
	mu       sync.Mutex
	entries  map[string]observation
}
type observation struct {
	owner string
	task  apicontract.Task
	read  apicontract.Call[json.RawMessage]
}

func NewObservations(b apicontract.Bindings, now func() time.Time, nonce func() string) *Observations {
	return &Observations{bindings: b, now: now, nonce: nonce, entries: map[string]observation{}}
}
func (o *Observations) CreateTask(ctx context.Context, c apicontract.Caller, name string, raw json.RawMessage) (apicontract.Task, error) {
	read, err := o.prepare(ctx, c, name, raw)
	if err != nil {
		return apicontract.Task{}, err
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	task := apicontract.Task{Operation: name, TaskID: o.nonce(), Status: "working", CreatedAt: o.now(), LastUpdatedAt: o.now(), TTLMS: 90000000, PollIntervalMS: 2000}
	o.entries[task.TaskID] = observation{owner: c.Actor.Identity, task: task, read: read}
	return task, nil
}
func (o *Observations) prepare(ctx context.Context, c apicontract.Caller, name string, raw json.RawMessage) (apicontract.Call[json.RawMessage], error) {
	switch name {
	case "run_wait":
		return prepareObservation(ctx, c, o.bindings.RunWait.Handler, raw)
	case "commit_wait":
		return prepareObservation(ctx, c, o.bindings.CommitWait.Handler, raw)
	case "events_wait":
		return prepareObservation(ctx, c, o.bindings.EventsWait.Handler, raw)
	case "promote_status":
		return prepareObservation(ctx, c, o.bindings.PromoteStatus.Handler, raw)
	default:
		return nil, publicerr.New(publicerr.InvalidInput, "Unknown observation.", "Use an observation tool.", nil)
	}
}
func prepareObservation[I, O any](ctx context.Context, c apicontract.Caller, h apicontract.Handler[I, O], raw json.RawMessage) (apicontract.Call[json.RawMessage], error) {
	var q I
	if err := json.Unmarshal(raw, &q); err != nil {
		return nil, err
	}
	read, err := h.Prepare(ctx, c, q)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context) (json.RawMessage, error) {
		v, err := read(ctx)
		if err != nil {
			return nil, err
		}
		return json.Marshal(v)
	}, nil
}
func (o *Observations) ReadTask(ctx context.Context, c apicontract.Caller, id string, cancel bool) (apicontract.Task, error) {
	o.mu.Lock()
	entry, ok := o.entries[id]
	if !ok || entry.owner != c.Actor.Identity {
		o.mu.Unlock()
		return apicontract.Task{}, publicerr.New(publicerr.InvalidInput, "Unknown observation.", "Attach a new observation.", nil)
	}
	if cancel {
		entry.task.Status = "cancelled"
		o.entries[id] = entry
	}
	if entry.task.Status != "working" {
		o.mu.Unlock()
		return entry.task, nil
	}
	o.mu.Unlock()
	data, err := entry.read(ctx)
	if err != nil {
		return apicontract.Task{}, err
	}
	result, _ := json.Marshal(map[string]any{"resultType": "complete", "content": []map[string]string{{"type": "text", "text": string(data)}}, "structuredContent": json.RawMessage(data), "isError": false})
	o.mu.Lock()
	defer o.mu.Unlock()
	entry = o.entries[id]
	if entry.task.Status == "working" {
		entry.task.Status = "completed"
		entry.task.Result = result
		entry.task.LastUpdatedAt = o.now()
		entry.read = nil
		o.entries[id] = entry
	}
	return entry.task, nil
}

func (o *Observations) WaitTask(ctx context.Context, c apicontract.Caller, id string) (apicontract.Task, error) {
	return o.ReadTask(ctx, c, id, false)
}
