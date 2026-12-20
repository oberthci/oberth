package service

import (
	"context"
	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"reflect"
	"slices"
	"time"
)

func (s *Service) prepareWait(ctx context.Context, a actor.Actor, q runQuery, timeout time.Duration) (func(context.Context) (apicontract.WaitResult, error), error) {
	a, err := s.allow(ctx, a, q.Action)
	if err != nil {
		return nil, err
	}
	if !validWaitUntil(q.Until) {
		return nil, bad("until")
	}
	if q.Action == "commit_wait" {
		q, err = s.commitQuery(ctx, a, q)
		if err != nil {
			return nil, err
		}
		if commitRevision(q) != "" && q.Repo != "" {
			if _, err := s.commitRun(ctx, a, q); err != nil && !missingCommitRun(err) {
				return nil, err
			}
			return func(ctx context.Context) (apicontract.WaitResult, error) { return s.waitCommitRun(ctx, a, q, timeout) }, nil
		}
	}
	r, err := s.resolveRun(ctx, a, q)
	if err != nil {
		return nil, err
	}
	q.Until = runWaitUntil(a, r, q.Action, q.Until)
	if err := validateHeldContinuation(q.Until, "after_holds", len(q.AfterHolds) > 0); err != nil {
		return nil, err
	}
	return func(ctx context.Context) (apicontract.WaitResult, error) {
		sub := s.c.Events.Subscribe(stateport.ChangeScope{Runs: []string{r.ID}, Invalidations: []string{r.Repo}})
		defer sub.Close()
		o := waitOptions{afterHolds: slices.Clone(q.AfterHolds), until: q.Until, timeout: timeout, changed: sub.C, run: r, actor: a, action: q.Action, endCursor: q.HoldEndCursor}
		if q.Until == "held" {
			done := s.watchHolds(ctx, a, eventQuery{RunIDs: []string{r.ID}}, timeout)
			defer done()
		}
		return s.wait(ctx, stateport.RunState{RunSummary: r.RunSummary, Revision: r.Revision}, o)
	}, nil
}

func ownAssistedRun(a actor.Actor, r stateport.Run) bool {
	return r.Origin.AssistRequested && a.Identity != "" && a.Identity == r.Origin.Actor
}

func runWaitUntil(a actor.Actor, r stateport.Run, tool, until string) string {
	if tool == "run_wait" && until == "" && ownAssistedRun(a, r) {
		return "held"
	}
	return until
}

func validateHeldContinuation(until, field string, present bool) error {
	if present && until != "held" {
		return bad(field)
	}
	return nil
}

func validWaitUntil(until string) bool {
	switch until {
	case "", "finished", "held", "any":
		return true
	default:
		return false
	}
}

type waitOptions struct {
	afterHolds []string
	until      string
	timeout    time.Duration
	changed    <-chan struct{}
	run        stateport.Run
	actor      actor.Actor
	action     string
	endCursor  int64
}

func (s *Service) wait(ctx context.Context, r stateport.RunState, o waitOptions) (apicontract.WaitResult, error) {
	if err := ctx.Err(); err != nil {
		return apicontract.WaitResult{}, err
	}
	timeout := o.timeout
	if timeout == 0 {
		timeout = toolTimeout(0)
	}
	wait, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	initial := r
	initial.RunSummary = r.Clone()
	var initialHolds []model.HeldNotice
	first := true
	for {
		observed, err := s.waitSnapshot(ctx, wait, &o)
		if err != nil {
			return s.waitReadFailure(ctx, wait, &o, err)
		}
		if first {
			initialHolds = observed.holds
			first = false
		}
		if waitReady(observed, o.until, initial, initialHolds) {
			return s.deliverWait(ctx, &o, observed.result)
		}
		var recheck <-chan time.Time
		if observed.unusableHold {
			// Live hold eligibility can change without a stored run change.
			recheck = time.After(time.Second)
		}
		select {
		case <-s.ctx.Done():
			return apicontract.WaitResult{}, refuse(unavailable)
		case <-wait.Done():
			return s.waitTimeout(ctx, &o)
		case <-o.changed:
		case <-recheck:
		}
	}
}

type observedWait struct {
	state        stateport.RunState
	result       apicontract.WaitResult
	holds        []model.HeldNotice
	unusableHold bool
}

func (s *Service) waitSnapshot(ctx, wait context.Context, o *waitOptions) (observedWait, error) {
	var out observedWait
	if err := s.authorizeWait(ctx, o); err != nil {
		return out, err
	}
	r, err := s.sharedRunState(ctx, readAuthority{o.actor, o.action}, o.run)
	if err != nil {
		return out, err
	}
	if r.Revision != o.run.Revision || !terminal(r.Status) && o.run.Origin.AssistRequested && o.run.Origin.NativeUID() == "" {
		o.run, err = s.c.Runs.Run(ctx, r.ID)
		if err != nil {
			return out, err
		}
	}
	o.run.RunSummary = r.RunSummary
	live := holdSnapshot{}
	if !terminal(r.Status) {
		live.holds, live.err = s.noticeHolds(wait, o.run)
	}
	current, err := s.viewWithHolds(ctx, o.actor, o.run, live)
	if err != nil {
		return out, err
	}
	out.result.UnarmedSteps = unarmedSteps(o.run)
	out.state, out.result.Run = r, &current
	out.holds, out.unusableHold, err = waitHolds(r, o, live)
	if err == nil && o.until == "held" {
		out.result.HoldEnds, err = s.waitHoldEnds(ctx, o, &out.holds)
		out.holds = slices.DeleteFunc(out.holds, func(h model.HeldNotice) bool { return holdEndContains(out.result.HoldEnds, h) })
		out.result.HeldNotices = out.holds
	}
	return out, err
}

func (s *Service) waitTimeout(ctx context.Context, o *waitOptions) (apicontract.WaitResult, error) {
	if ctx.Err() != nil {
		return apicontract.WaitResult{}, ctx.Err()
	}
	out, err := s.waitSnapshot(ctx, ctx, o)
	if err != nil {
		return apicontract.WaitResult{}, err
	}
	out.result.TimedOut = true
	return s.deliverWait(ctx, o, out.result)
}

func (s *Service) deliverWait(ctx context.Context, o *waitOptions, result apicontract.WaitResult) (apicontract.WaitResult, error) {
	if err := s.authorizeWaitDelivery(ctx, o); err != nil {
		return apicontract.WaitResult{}, err
	}
	if o.until == "held" {
		result.AfterHolds = result.HoldContinuation(o.afterHolds)
	}
	result.HoldEndCursor = o.endCursor
	return result, nil
}

func (s *Service) authorizeWait(ctx context.Context, o *waitOptions) error {
	a, err := s.allow(ctx, o.actor, o.action)
	if err != nil {
		return err
	}
	_, err = s.resolveRepo(ctx, a, o.run.Repo)
	o.actor = a
	return err
}
func (s *Service) authorizeWaitDelivery(ctx context.Context, o *waitOptions) error {
	before := o.actor
	if err := s.authorizeWait(ctx, o); err != nil {
		return err
	}
	if !sameReadAuthority(before, o.actor) {
		return refuse(forbidden)
	}
	return nil
}

func waitReady(observed observedWait, until string, initial stateport.RunState, initialHolds []model.HeldNotice) bool {
	return len(observed.result.HoldEnds) > 0 || terminal(observed.state.Status) || until == "any" && !reflect.DeepEqual(observed.state, initial) || waitHoldsReady(until, observed.holds, initialHolds)
}
func waitHolds(r stateport.RunState, o *waitOptions, live holdSnapshot) ([]model.HeldNotice, bool, error) {
	if o.until != "held" && o.until != "any" || !o.run.Origin.AssistRequested || terminal(r.Status) {
		return nil, false, nil
	}
	if live.err != nil {
		return nil, false, live.err
	}
	out := make([]model.HeldNotice, 0, len(live.holds))
	unusable := false
	for _, h := range live.holds {
		if !heldStepBinding(r.ID, h) || h.ResumeRecorded() {
			continue
		}
		if slices.Contains(o.afterHolds, h.ContinuationKey()) {
			continue
		}
		if holdResumePending(o.run, h) {
			unusable = true
			continue
		}
		notice := h.Notice()
		notice.Step = o.run.StepNames().StepSelector(notice.Step)
		out = append(out, notice)
	}
	return out, unusable, nil
}

func (s *Service) waitReadFailure(ctx, wait context.Context, o *waitOptions, err error) (apicontract.WaitResult, error) {
	if ctx.Err() != nil {
		return apicontract.WaitResult{}, ctx.Err()
	}
	if wait.Err() != nil {
		return s.waitTimeout(ctx, o)
	}
	return apicontract.WaitResult{}, err
}

func waitHoldsReady(until string, current, initial []model.HeldNotice) bool {
	switch until {
	case "held":
		return len(current) > 0
	case "any":
		return !sameAnyHolds(current, initial)
	default:
		return false
	}
}

func (s *Service) waitHoldEnds(ctx context.Context, o *waitOptions, offered *[]model.HeldNotice) ([]model.HoldEnd, error) {
	reader := holdReader(ctx, o.actor.Identity)
	ends, cursor, err := s.readHoldEnds(ctx, o.run, o.endCursor, func(end model.HoldEnd) bool {
		if !resumedBy(end, reader) {
			return false
		}
		// The receipt can arrive after this wait's live snapshot.
		*offered = slices.DeleteFunc(*offered, func(h model.HeldNotice) bool {
			return h.ContinuationKey() == end.ContinuationKey()
		})
		return true
	})
	if err != nil && len(*offered) > 0 {
		s.c.OnError(err)
		return nil, nil
	}
	o.endCursor = cursor
	return ends, err
}
