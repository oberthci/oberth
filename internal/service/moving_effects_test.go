package service_test

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
)

type testMovingGit struct {
	Remote  func(context.Context, string, string) (gitport.Ref, error)
	Prepare func(context.Context, gitport.PromotionRequest) (gitport.Promotion, error)
	Push    func(context.Context, model.Publication) (gitport.PublicationReceipt, error)
}

func (f *testMovingGit) RemoteRef(ctx context.Context, repo, ref string) (gitport.Ref, error) {
	return f.Remote(ctx, repo, ref)
}
func (f *testMovingGit) PreparePromotion(ctx context.Context, q gitport.PromotionRequest) (gitport.Promotion, error) {
	return f.Prepare(ctx, q)
}
func (f *testMovingGit) Publish(ctx context.Context, p model.Publication) (gitport.PublicationReceipt, error) {
	return f.Push(ctx, p)
}

type testHolds struct {
	ContinueFunc func(context.Context, stateport.Run, apicontract.RunResumeArgs) (apicontract.ResumeResult, bool, error)
	PatchFunc    func(context.Context, stateport.Run, apicontract.RunPatchArgs) (apicontract.RunPatch, error)
	ResumeFunc   func(context.Context, stateport.Run, model.LiveHold, service.HoldResumption) error
	mu           sync.Mutex
	live         map[string][]model.LiveHold
	Listing      func(context.Context, stateport.Run) ([]model.LiveHold, error)
	Stop         func(context.Context, stateport.Run, model.LiveHold) error
	GoOnFunc     func(context.Context, stateport.Run, model.LiveHold) error
	Execute      func(context.Context, stateport.Run, model.LiveHold, apicontract.RunHoldExecArgs) (apicontract.ExecResult, error)
	Preflight    func() error
}

func (f *testHolds) setLive(id string, rows []model.LiveHold) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.live == nil {
		f.live = map[string][]model.LiveHold{}
	}
	f.live[id] = append([]model.LiveHold{}, rows...)
}

// rerun mirrors the executor: a confirmed dispatch ends the offer at once.
func (f *testHolds) rerun(h model.LiveHold) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.live[h.RunID] = slices.DeleteFunc(f.live[h.RunID], func(row model.LiveHold) bool { return row.ContinuationKey() == h.ContinuationKey() })
}
func (f *testHolds) List(ctx context.Context, r stateport.Run) ([]model.LiveHold, error) {
	if f.Listing != nil {
		return f.Listing(ctx, r)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]model.LiveHold{}, f.live[r.ID]...), nil
}
func (f *testHolds) Abandon(ctx context.Context, r stateport.Run, h model.LiveHold) error {
	return f.Stop(ctx, r, h)
}
func (f *testHolds) GoOn(ctx context.Context, r stateport.Run, h model.LiveHold) error {
	if f.GoOnFunc != nil {
		return f.GoOnFunc(ctx, r, h)
	}
	return f.Abandon(ctx, r, h)
}
func (f *testHolds) Exec(ctx context.Context, r stateport.Run, h model.LiveHold, q service.HoldInspection) (apicontract.ExecResult, error) {
	if f.Preflight != nil {
		if err := f.Preflight(); err != nil {
			return apicontract.ExecResult{}, err
		}
	}
	if err := q.BeforeExec(ctx); err != nil {
		return apicontract.ExecResult{}, err
	}
	return f.Execute(ctx, r, h, q.Args)
}

type testTimers struct {
	mu   sync.Mutex
	jobs []*timer
}
type timer struct {
	owner   *testTimers
	delay   time.Duration
	call    func()
	stopped bool
}

func (t *timer) Stop() bool {
	t.owner.mu.Lock()
	defer t.owner.mu.Unlock()
	old := t.stopped
	t.stopped = true
	return !old
}
func (f *testTimers) After(delay time.Duration, call func()) service.Timer {
	f.mu.Lock()
	defer f.mu.Unlock()
	t := &timer{owner: f, delay: delay, call: call}
	f.jobs = append(f.jobs, t)
	return t
}
func (f *testTimers) Fire() bool {
	f.mu.Lock()
	var call func()
	for _, t := range f.jobs {
		if !t.stopped {
			t.stopped = true
			call = t.call
			break
		}
	}
	f.mu.Unlock()
	if call == nil {
		return false
	}
	call()
	return true
}
func (f *testTimers) Delays() []time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []time.Duration{}
	for _, t := range f.jobs {
		if !t.stopped {
			out = append(out, t.delay)
		}
	}
	return out
}

func (f *testHolds) Pickup(_ context.Context, _ stateport.Run, h model.LiveHold, expectS *int64) (time.Time, error) {
	if expectS != nil {
		return at().Add(time.Duration(*expectS) * time.Second), nil
	}
	if !h.OpenBy.IsZero() {
		return h.OpenBy, nil
	}
	return at().Add(time.Duration(h.RemainingMS) * time.Millisecond), nil
}

func (f *testHolds) Resume(ctx context.Context, r stateport.Run, h model.LiveHold, q service.HoldResumption) error {
	return f.ResumeFunc(ctx, r, h, q)
}

func (f *testHolds) Patch(ctx context.Context, r stateport.Run, q apicontract.RunPatchArgs) (apicontract.RunPatch, error) {
	return f.PatchFunc(ctx, r, q)
}

func (f *testHolds) ContinueResume(ctx context.Context, r stateport.Run, q apicontract.RunResumeArgs) (apicontract.ResumeResult, bool, error) {
	if f.ContinueFunc == nil {
		return apicontract.ResumeResult{}, false, nil
	}
	return f.ContinueFunc(ctx, r, q)
}
