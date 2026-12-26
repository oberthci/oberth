package service

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

type holdRequest struct {
	actor              actor.Actor
	run                stateport.Run
	step, reason, kind string
	category           string
	argv               []string
	timeoutS           int
	execID             string
}
type holdLease struct {
	run  stateport.Run
	hold model.LiveHold
}

type missingHoldError struct{ error }

func (e *missingHoldError) Unwrap() error { return e.error }

func (s *Service) liveHolds(ctx context.Context, r stateport.Run) ([]model.LiveHold, error) {
	if !r.HoldCandidate() {
		return []model.LiveHold{}, nil
	}
	holds, err := s.c.Holds.List(ctx, r)
	if err != nil {
		s.c.OnError(fmt.Errorf("look up live holds for run %s: %w (cause: %v)", r.ID, err, holdLookupCause(err)))
	}
	if err != nil {
		return holds, err
	}
	current := make([]model.LiveHold, 0, len(holds))
	for _, h := range holds {
		// A released helper can exit before the cached Pod does. Its exact
		// native binding still identifies the acknowledgement without a reply.
		if unobservedHoldBinding(r, h) {
			release, err := s.c.HoldStore.HoldRelease(ctx, holdCycleIntent(r, h, ""))
			if err != nil {
				return nil, err
			}
			if release == "released" {
				continue
			}
		}
		if selectedHoldBinding(r, h) {
			h, err = s.currentHoldReadiness(ctx, r, h)
			if err != nil {
				return nil, err
			}
		}
		current = append(current, h)
	}
	return current, nil
}

func unobservedHoldBinding(r stateport.Run, h model.LiveHold) bool {
	return h.AvailabilityUnknown && h.Generation == 0 && h.RunID == r.ID && h.NodeID != "" && h.PodUID != ""
}

func holdLookupCause(err error) string {
	if cause := errors.Unwrap(err); cause != nil {
		return cause.Error()
	}
	return "none"
}

func (s *Service) listedHolds(ctx context.Context, r stateport.Run) holdSnapshot {
	if !r.WithinHoldWindow(s.c.Now().Add(-admissioncontract.MaxHoldTTL - time.Minute)) {
		return holdSnapshot{}
	}
	holds, err := s.liveHolds(ctx, r)
	return holdSnapshot{holds, err}
}
func (s *Service) selectedHold(ctx context.Context, r stateport.Run, step string) (model.LiveHold, error) {
	rows, err := s.liveHolds(ctx, r)
	if err != nil {
		return model.LiveHold{}, err
	}
	h, err := s.selectHold(ctx, r, rows, step)
	if err != nil {
		return h, err
	}
	switch h.Reason {
	case model.HoldReleasePendingReason:
		return model.LiveHold{}, stateport.CheckHoldRelease("pending")
	case model.HoldReleasedReason:
		return model.LiveHold{}, stateport.CheckHoldRelease("released")
	}
	return h, nil
}

func (s *Service) selectHold(ctx context.Context, r stateport.Run, rows []model.LiveHold, step string) (model.LiveHold, error) {
	if !r.Origin.AssistRequested {
		return model.LiveHold{}, refuse(holdNotRequested)
	}
	names := r.StepNames()
	selected := selectedHoldRows(rows, step, names)
	if len(selected) == 0 {
		var path *string
		if step != "" {
			path = new(names.StepPath(step))
		}
		released, err := s.c.HoldStore.HoldReleased(ctx, r.ID, path, r.Origin.NativeUID())
		if err != nil {
			return model.LiveHold{}, err
		}
		if released {
			return model.LiveHold{}, stateport.CheckHoldRelease("released")
		}
		if step != "" && len(rows) > 0 {
			return model.LiveHold{}, &missingHoldError{refuse(holdStepMissing)}
		}
		return model.LiveHold{}, &missingHoldError{refuse(holdInactive)}
	}
	if len(selected) > 1 {
		return model.LiveHold{}, bad("step")
	}
	h := selected[0]
	if !selectedHoldBinding(r, h) {
		return model.LiveHold{}, publicerr.New(publicerr.InvalidTransition, "hold does not match run", model.HoldRetryRemedy, nil)
	}
	if h.Reason == model.HoldClosedReason {
		return model.LiveHold{}, publicerr.New(publicerr.InvalidTransition, model.HoldClosedReason, model.HoldGoneRemedy, nil)
	}
	return h, nil
}

func (s *Service) heldForResume(ctx context.Context, r stateport.Run, step string) (model.LiveHold, error) {
	h, err := s.selectedHold(ctx, r, step)
	if step != "" && errors.As(err, new(*missingHoldError)) {
		steps, readErr := s.c.Runs.Steps(ctx, r.ID)
		if readErr != nil {
			return model.LiveHold{}, readErr
		}
		if problem := stateport.UnconfirmedHold(r, step, steps); problem != nil {
			return model.LiveHold{}, problem
		}
	}
	return h, err
}

func selectedHoldRows(rows []model.LiveHold, step string, names admissioncontract.Plan) []model.LiveHold {
	if step == "" {
		rows = slices.DeleteFunc(slices.Clone(rows), omittedReleasedHold)
	}
	var selected []model.LiveHold
	for _, h := range rows {
		if step == "" && h.AvailabilityUnknown {
			continue
		}
		if step == "" || names.StepSelector(h.Step) == step {
			selected = append(selected, h)
		}
	}
	if step == "" && len(selected) == 0 {
		selected = rows
	}
	return selected
}

func (s *Service) holdAction(ctx context.Context, q holdRequest) (holdLease, error) {
	release, err := s.acquire(ctx, "hold:"+q.run.ID)
	if err != nil {
		return holdLease{}, err
	}
	defer release()
	r, err := s.c.Runs.Run(ctx, q.run.ID)
	if err != nil {
		return holdLease{}, err
	}
	h, err := s.selectedActionHold(ctx, r, q)
	if err != nil {
		return holdLease{}, err
	}
	if err = s.ReconcileHold(ctx, h); err != nil {
		return holdLease{}, err
	}
	r, err = s.c.Runs.Run(ctx, r.ID)
	if err != nil {
		return holdLease{}, err
	}
	lease := holdLease{run: r, hold: h}
	if q.kind == "exec" {
		return lease, nil
	}
	return lease, s.auditHoldAction(ctx, q, lease)
}
func (s *Service) auditHoldAction(ctx context.Context, q holdRequest, lease holdLease) error {
	r, h := lease.run, lease.hold
	action := "run_hold_" + q.kind
	if q.kind == "abandon" {
		action = "run_hold_release"
	}
	if _, err := s.prepareHold(ctx, apicontract.Caller{Actor: q.actor}, r.ID, action); err != nil {
		return err
	}
	reason := reasonAssisted
	if q.kind == "abandon" {
		reason = reasonHoldAbandon
	}
	a := stateport.Action{Actor: q.actor.Identity, Reason: q.reason, Events: []stateport.EventWrite{s.event(r, model.EventRunUpdated, reason, "assist:"+q.kind+":"+strconv.FormatInt(r.Revision, 10))}}
	intent := stateport.HoldAction{Participant: s.holdParticipant(ctx, q.actor.Identity), RunID: r.ID, Step: h.Step, NodeID: h.NodeID, PodUID: h.PodUID, Kind: q.kind, Revision: r.Revision, Argv: q.argv, TimeoutS: q.timeoutS}
	if q.kind == "abandon" {
		intent = holdCycleIntent(r, h, "abandon")
		intent.Category = q.category
		a.Events = nil
	}
	if q.kind == "exec" {
		intent.Kind = "cycle"
		intent.Cycle = &stateport.AssistCycleChange{Operation: "exec", NativeUID: r.Origin.NativeUID(), Generation: h.Generation, RestartCount: h.RestartCount, ExecID: q.execID}
	}
	return s.c.HoldStore.Assist(ctx, a, intent)
}
func (s *Service) PrepareRunHoldList(ctx context.Context, c apicontract.Caller, q apicontract.RunHoldListArgs) (apicontract.Call[apicontract.HoldPage], error) {
	a, err := s.allow(ctx, c.Actor, "run_hold_list")
	if err != nil {
		return nil, err
	}
	r, err := s.resolveRun(ctx, a, runQuery{ID: q.ID, View: true})
	if err != nil {
		return nil, err
	}
	if err := pushHoldPolicy(a, r); err != nil {
		return nil, err
	}
	return bounded(func(ctx context.Context) (apicontract.HoldPage, error) {
		return authorizedRead(ctx, s, readAuthority{a, "run_hold_list"}, func(ctx context.Context, current actor.Actor) (apicontract.HoldPage, error) {
			return s.readRunHoldList(holdCallerContext(ctx, c), current, r, q.HoldEndCursor)
		})
	}), nil
}
func (s *Service) readRunHoldList(ctx context.Context, current actor.Actor, r stateport.Run, after int64) (apicontract.HoldPage, error) {
	if _, err := s.resolveRepo(ctx, current, r.Repo); err != nil {
		return apicontract.HoldPage{}, err
	}
	r, err := s.c.Runs.LookupRun(ctx, []string{r.Repo}, r.ID)
	if err != nil {
		return apicontract.HoldPage{}, err
	}
	if err := pushHoldPolicy(current, r); err != nil {
		return apicontract.HoldPage{}, err
	}
	// Only active assisted discovery needs the complete sealed admission.
	if r.Origin.AssistRequested && !terminal(r.Status) {
		r, err = s.c.Runs.ResolveRun(ctx, []string{r.Repo}, r.ID)
		if err != nil {
			return apicontract.HoldPage{}, err
		}
	}
	unarmed := unarmedSteps(r)
	rows, err := s.noticeHolds(ctx, r)
	if err != nil {
		return apicontract.HoldPage{}, err
	}
	rows = slices.DeleteFunc(rows, omittedReleasedHold)
	for _, step := range unarmed {
		rows = append(rows, model.LiveHold{HeldNotice: model.HeldNotice{RunID: r.ID, Step: r.StepNames().StepPath(step.Step), Reason: step.Reason}})
	}
	rows, err = s.failedHoldRows(ctx, r, rows)
	if err != nil {
		return apicontract.HoldPage{}, err
	}
	rows = namedHolds(r, rows)
	listUpstreamSteps(r.ID, rows)
	ends, cursor, historyErr := s.readHoldEnds(ctx, r, after)
	if historyErr != nil {
		s.c.OnError(historyErr)
	}
	return apicontract.HoldPage{Holds: rows, HoldEnds: ends, HoldEndCursor: cursor, HoldEndsUnavailable: historyErr != nil}, nil
}

func (s *Service) recordHolds(ctx context.Context, a actor.Actor, r stateport.Run, saved *holdSnapshot) (holdSnapshot, error) {
	if saved == nil {
		return s.viewHolds(ctx, a, r)
	}
	if !a.CanTouchRepository(r.Repo) {
		return holdSnapshot{}, refuse(forbidden)
	}
	return *saved, nil
}

func namedHolds(r stateport.Run, rows []model.LiveHold) []model.LiveHold {
	rows = slices.Clone(rows)
	names := r.StepNames()
	for i := range rows {
		rows[i].HeldNotice = heldCommand(r, rows[i].HeldNotice)
		rows[i].Step = names.StepSelector(rows[i].Step)
	}
	return rows
}

func (s *Service) prepareHold(ctx context.Context, c apicontract.Caller, id, action string) (holdRequest, error) {
	a, err := s.allow(ctx, c.Actor, action)
	if err != nil {
		return holdRequest{}, err
	}
	r, err := s.resolveRun(ctx, a, runQuery{ID: id})
	if err == nil && action == "run_hold_release" {
		err = pushRunActionPolicy(a, r)
	}
	if err == nil {
		err = holdToolPolicy(a, r)
	}
	return holdRequest{actor: a, run: r}, err
}
func (s *Service) PrepareRunHoldRelease(ctx context.Context, c apicontract.Caller, q apicontract.RunHoldReleaseArgs) (apicontract.Call[apicontract.Receipt], error) {
	r, err := s.prepareHold(ctx, c, q.ID, "run_hold_release")
	if err != nil {
		return nil, err
	}
	switch q.Category {
	case "outside-container", "needs-design", "logs", "refused", "deadline", "guidance", "infra", "other", "go-on":
	default:
		return nil, bad("category")
	}
	if publicerr.CheckMessage(q.Reason, 40) != nil || q.Category == "other" && strings.TrimSpace(q.Reason) == "" {
		return nil, bad("reason")
	}
	r.step, r.reason, r.kind = q.Step, q.Reason, "abandon"
	r.category = q.Category
	return bounded(func(ctx context.Context) (apicontract.Receipt, error) {
		ctx = holdCallerContext(ctx, c)
		lease, err := s.holdAction(ctx, r)
		if err != nil {
			return apicontract.Receipt{}, err
		}
		if r.category == "go-on" {
			err = s.c.Holds.GoOn(ctx, lease.run, lease.hold)
		} else {
			err = s.c.Holds.Abandon(ctx, lease.run, lease.hold)
		}
		if err == nil {
			err = s.acknowledgeHoldRelease(ctx, r, lease)
		}
		return apicontract.Receipt{ID: lease.run.ID, State: reasonHoldAbandon}, err
	}), nil
}
func (s *Service) PrepareRunHoldExec(ctx context.Context, c apicontract.Caller, q apicontract.RunHoldExecArgs) (apicontract.Call[apicontract.ExecResult], error) {
	r, err := s.prepareHold(ctx, c, q.ID, "run_hold_exec")
	if err != nil {
		return nil, err
	}
	if c, err = holdAgentCaller(c, q.Agent); err != nil {
		return nil, err
	}
	if len(q.Stdin) > model.MaxHoldStdin {
		return nil, publicerr.New(publicerr.InvalidInput, "command stdin exceeds 65536 bytes", "Pipe at most 65536 bytes into this command.", nil)
	}
	q.TimeoutS = cmp.Or(q.TimeoutS, 60)
	q.Argv = slices.Clone(q.Argv)
	r.step, r.reason, r.kind = q.Step, q.Reason, "exec"
	r.argv, r.timeoutS = q.Argv, q.TimeoutS
	return func(ctx context.Context) (apicontract.ExecResult, error) {
		ctx = holdCallerContext(ctx, c)
		q, r := q, r
		r.execID = rand.Text()
		op, cancel := context.WithTimeout(ctx, time.Duration(q.TimeoutS)*time.Second)
		defer cancel()
		lease, err := s.holdAction(op, r)
		if err != nil {
			return apicontract.ExecResult{}, err
		}
		q.ID, q.Step = lease.run.ID, lease.hold.Step
		committed := false
		out, err := s.c.Holds.Exec(op, lease.run, lease.hold, HoldInspection{Args: q, SecretPush: s.secretStepPush(r.actor, lease.run), BeforeExec: func(ctx context.Context) error {
			err := s.auditHoldAction(ctx, r, lease)
			committed = err == nil
			return err
		}})
		if !committed || inspectionRefused(err) {
			refusal := holdRefusal(lease.run, lease.hold)
			if committed {
				refusal.ExecID = r.execID
			}
			return out, s.recordHoldRefusal(ctx, stateport.Action{Actor: r.actor.Identity}, refusal, err)
		}
		cause := ""
		exit := new(out.ExitCode)
		if out.ExitCode != 0 {
			cause = "exec_failed"
		}
		if err != nil {
			cause, exit = "dispatch_unknown", nil
			if errors.Is(err, context.DeadlineExceeded) {
				cause = "exec_timeout"
			}
		}
		_ = s.checkpointHold(ctx, r.actor.Identity, lease, stateport.AssistCycleChange{Cause: cause, Exit: exit, ExecID: r.execID, ExecSHA256: (stateport.HoldAction{Argv: q.Argv}).Audit("").ArgvSHA256})
		if err == nil {
			out.OtherOpenHolds = s.otherOpenHolds(ctx, lease.run, lease.hold.HeldNotice)
		}
		return out, err
	}, nil
}

func selectedHoldBinding(r stateport.Run, h model.LiveHold) bool {
	return h.RunID == r.ID && h.NodeID != "" && h.PodUID != "" && h.PodName != "" && h.Generation > 0 && h.State != "rerunning"
}

func defaultHoldPolicy(a actor.Actor, r stateport.Run) error {
	if r.Origin.AssistDefault && !a.Admin && a.Identity != r.Origin.Actor {
		return refuse(defaultHoldOwner)
	}
	return nil
}

func omittedReleasedHold(h model.LiveHold) bool { return h.Reason == model.HoldReleasedReason }

func pushRunActionPolicy(a actor.Actor, r stateport.Run) error {
	if err := pushHoldPolicy(a, r); err != nil {
		return publicerr.New(publicerr.Forbidden, "This operation requires more authority.", "Use an identity authorized for this operation.", nil)
	}
	return nil
}

func pushHoldPolicy(a actor.Actor, r stateport.Run) error {
	if a.PushOnly() && a.Identity != r.Origin.Actor {
		return publicerr.New(publicerr.Forbidden, "Run requires its owning identity.", "Use the identity that started this run.", nil)
	}
	return nil
}
func holdToolPolicy(a actor.Actor, r stateport.Run) error {
	if err := pushHoldPolicy(a, r); err != nil {
		return err
	}
	return defaultHoldPolicy(a, r)
}
