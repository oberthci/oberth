package service

import (
	"context"
	"encoding/base32"
	"encoding/json"
	"slices"
	"sort"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

const heldPage = 32
const heldIdentities = 256
const taskIDLength = 26

func validateAfterTask(id string) error {
	if id == "" {
		return nil
	}
	// Task IDs use rand.Text's standard RFC 4648 alphabet.
	encoding := base32.StdEncoding.WithPadding(base32.NoPadding)
	if len(id) == taskIDLength {
		decoded, err := encoding.DecodeString(id)
		if err == nil && len(decoded) == encoding.DecodedLen(len(id)) {
			return nil
		}
	}
	return publicerr.New(publicerr.InvalidInput, "Invalid after_task ID.", "Use the server's taskId (26 capital letters and digits), not the host's background ID.", nil)
}

func taskAfterHoldsError(q apicontract.RunWaitArgs) error {
	after := q.AfterTask
	if after == "" {
		after = "<taskId>"
	}
	problem := publicerr.New(publicerr.InvalidInput, "Task held waits use after_task in place of after_holds.", "Use the previous server taskId as after_task.", nil)
	problem.Context = []string{"Next: " + stepmodel.TaskWait("run_wait", q.ID, "held", after).CallText()}
	return problem
}

func (s *Service) observedLiveHolds(ctx context.Context, r stateport.Run, omitPending bool) ([]model.HeldNotice, map[string]bool, bool) {
	if !r.Origin.AssistRequested {
		return nil, nil, false
	}
	rows, err := s.noticeHolds(ctx, r)
	if err != nil {
		return nil, nil, true
	}
	out := []model.HeldNotice{}
	pending := map[string]bool{}
	incomplete := false
	for _, h := range rows {
		if h.AvailabilityUnknown {
			incomplete = true
			continue
		}
		if h.ResumeRecorded() {
			continue
		}
		if holdResumePending(r, h) {
			pending[h.Identity()] = true
			if omitPending {
				continue
			}
		}
		if len(out) == heldIdentities {
			incomplete = true
			continue
		}
		out = append(out, h.Notice())
	}
	if waiting, ok := ctx.Value(taskHoldWaitKey{}).(*bool); ok {
		*waiting = len(pending) > 0
	}
	return out, pending, incomplete
}

func holdResumePending(r stateport.Run, h model.LiveHold) bool {
	return !terminal(r.Status) && h.ResumePending()
}

type holdContinuation struct {
	State   observationState
	ID      string
	Pending map[string]bool
}

func (s *Service) inheritObservation(ctx context.Context, a actor.Actor, v stateport.ObservationRecord, next holdContinuation) (observationState, error) {
	state := next.State
	store, err := s.observationStore()
	if err != nil {
		return state, err
	}
	old, err := store.PredecessorObservation(ctx, a.Identity, next.ID)
	if err != nil {
		if publicerr.Classify(err).Code() == publicerr.NotFound {
			state.Incomplete = true
			return state, nil
		}
		return state, err
	}
	if !sameObservationRun(old, v) {
		return state, bad("after_task")
	}
	var previous observationState
	if err := json.Unmarshal(old.State, &previous); err != nil {
		return state, observationStateRefusal(err)
	}
	if err := s.authorizeObservation(ctx, a, old, previous); err != nil {
		return state, err
	}
	if !s.c.Now().Before(old.Expires) {
		state.Incomplete = true
		return state, nil
	}
	if previous.Until == "held" {
		state.EndCursor = max(state.EndCursor, previous.EndCursor)
		state.Cursor, state.Delivered = previous.Cursor, slices.Clone(previous.Delivered)
		state.Rearmed = slices.Clone(previous.Rearmed)
		rearmPendingHolds(&state, next.Pending)
	}
	mergeSavedHolds(&state, previous)
	return state, nil
}

func rearmPendingHolds(state *observationState, pending map[string]bool) {
	state.Delivered = slices.DeleteFunc(state.Delivered, func(id string) bool {
		if !pending[id] {
			return false
		}
		state.Rearmed = append(state.Rearmed, id)
		return true
	})
}

func sameObservationRun(old, current stateport.ObservationRecord) bool {
	return old.Target == current.Target && old.Repo == current.Repo && (old.Tool == "run_wait" || old.Tool == "commit_wait")
}

func mergeSavedHolds(state *observationState, previous observationState) {
	state.Incomplete = state.Incomplete || previous.Incomplete
	seen := map[string]bool{}
	saved := []model.HeldNotice{}
	for _, h := range append(state.Saved, previous.Saved...) {
		identity := h.Identity()
		if seen[identity] || slices.Contains(state.Delivered, identity) {
			continue
		}
		if len(saved) == heldIdentities {
			state.Incomplete = true
			break
		}
		seen[identity] = true
		saved = append(saved, h)
	}
	state.Saved = saved
}

type holdEvaluation struct {
	Record  *stateport.ObservationRecord
	State   *observationState
	Run     stateport.Run
	Result  apicontract.WaitResult
	live    []model.HeldNotice
	pending map[string]bool
}

func (s *Service) evaluateHoldObservation(ctx context.Context, e holdEvaluation) (any, bool, error) {
	v, state := e.Record, e.State
	page, err := s.c.Events.Events(ctx, stateport.EventFilter{Repositories: []string{v.Repo}, RunIDs: []string{v.Target}, Kinds: []model.EventKind{model.EventRunHeld}, After: state.Cursor, Limit: 500, InitialHistory: true})
	if err != nil {
		return nil, false, err
	}
	state.Incomplete = state.Incomplete || page.Gap
	live, pending, unknown := s.observedLiveHolds(ctx, e.Run, false)
	state.Incomplete = state.Incomplete || unknown
	mergePendingHolds(state, live, pending)
	if terminal(e.Run.Status) {
		state.Delivered = append(state.Delivered, state.Rearmed...)
		state.Rearmed = nil
	}
	if !s.c.Now().Before(v.Deadline) {
		pending = nil
	}
	e.live, e.pending = live, pending
	blocked, err := s.accountJournalHolds(ctx, &e, page)
	if err != nil {
		return nil, false, err
	}
	more, err := s.accountRemainingHolds(ctx, &e)
	if err != nil {
		return nil, false, err
	}
	blocked = blocked || more
	complete := !page.HasMore && !blocked && !state.Incomplete
	ready := s.holdObservationReady(&e, complete)
	for i := range e.Result.HeldNotices {
		e.Result.HeldNotices[i] = currentHoldAvailability(e.Result.HeldNotices[i], live)
		e.Result.HeldNotices[i] = heldCommand(e.Run, e.Result.HeldNotices[i])
		e.Result.HeldNotices[i].Step = e.Run.StepNames().StepSelector(e.Result.HeldNotices[i].Step)
	}
	return e.Result, ready, nil
}

// Journal and saved notices keep entry facts; a current observation supplies availability.
func currentHoldAvailability(notice model.HeldNotice, live []model.HeldNotice) model.HeldNotice {
	for _, current := range live {
		if current.ContinuationKey() == notice.ContinuationKey() {
			notice.Actionable, notice.Reason = current.Actionable, current.Reason
			break
		}
	}
	return notice
}

func (s *Service) accountJournalHolds(ctx context.Context, e *holdEvaluation, page model.EventPage) (bool, error) {
	var err error
	reader := model.HoldCaller{Actor: e.Record.Owner, Label: e.State.Watcher.Agent, Host: e.State.Watcher.Host}
	e.Result.HoldEnds, e.State.EndCursor, err = s.readHoldEnds(ctx, e.Run, e.State.EndCursor, func(end model.HoldEnd) bool {
		return resumedBy(end, reader)
	})
	if err != nil {
		return false, err
	}
	e.Result.HeldNotices = []model.HeldNotice{}
	return s.accountHoldPage(ctx, page, e)
}

func (s *Service) accountRemainingHolds(ctx context.Context, e *holdEvaluation) (bool, error) {
	remaining := append(slices.Clone(e.State.Saved), e.live...)
	sort.Slice(remaining, func(i, j int) bool { return remaining[i].Identity() < remaining[j].Identity() })
	blocked := false
	for _, h := range remaining {
		accounted, err := s.accountUnendedHold(ctx, e, h)
		if err != nil {
			return false, err
		}
		if !accounted {
			blocked = true
		}
	}
	return blocked, nil
}

func (s *Service) accountHoldPage(ctx context.Context, page model.EventPage, e *holdEvaluation) (bool, error) {
	blocked := false
	for _, event := range page.Events {
		var h model.HeldNotice
		if json.Unmarshal(event.Data, &h) != nil || h.RunID != e.Record.Target {
			e.State.Incomplete = true
			blocked = true
			continue
		}
		accounted, err := s.accountUnendedHold(ctx, e, h)
		if err != nil {
			return false, err
		}
		if !accounted {
			blocked = true
		}
		if !blocked {
			e.State.Cursor = event.ID
		}
	}
	if !blocked {
		e.State.Cursor = page.NextAfterID
	}
	return blocked, nil
}

func (s *Service) accountUnendedHold(ctx context.Context, e *holdEvaluation, h model.HeldNotice) (bool, error) {
	if holdEndContains(e.Result.HoldEnds, h) {
		return true, nil
	}
	_, ended, err := s.holdEndRecord(ctx, e.Run, h)
	if err != nil || ended {
		return ended, err
	}
	if !slices.ContainsFunc(e.live, func(current model.HeldNotice) bool {
		return current.ContinuationKey() == h.ContinuationKey()
	}) {
		recorded, err := s.holdResumeRecorded(ctx, e.Run, h)
		if err != nil {
			return false, err
		}
		if recorded {
			return terminal(e.Run.Status), nil
		}
	}
	return accountHold(e, h, e.pending), nil
}

func accountHold(e *holdEvaluation, h model.HeldNotice, pending map[string]bool) bool {
	state, out, deadline := e.State, &e.Result, e.Record.Deadline
	identity := h.Identity()
	// A deadline ends this wait, but leaves recovery armed for its successor.
	if slices.Contains(state.Delivered, identity) || (pending == nil && slices.Contains(state.Rearmed, identity)) {
		return true
	}
	if h.HeldSince.IsZero() || (len(state.Delivered)+len(state.Rearmed) == heldIdentities && !slices.Contains(state.Rearmed, identity)) {
		state.Incomplete = true
		return false
	}
	if pending[identity] || h.HeldSince.After(deadline) || len(out.HeldNotices) == heldPage {
		return false
	}
	state.Delivered = append(state.Delivered, identity)
	state.Rearmed = slices.DeleteFunc(state.Rearmed, func(id string) bool { return id == identity })
	out.HeldNotices = append(out.HeldNotices, h)
	return true
}

func (s *Service) deliverHeldNotices(ctx context.Context, r stateport.Run, notices []model.HeldNotice, live holdSnapshot) []model.HeldNotice {
	if len(notices) == 0 {
		return notices
	}
	current := s.unendedLiveHolds(ctx, r, live.holds)
	out := slices.Clone(notices)
	for i, h := range out {
		verified := live.err == nil && slices.ContainsFunc(current, func(row model.LiveHold) bool {
			return verifiedHoldNotice(r.ID, h, row)
		})
		if !verified {
			out[i] = s.historicalHold(ctx, r, h)
		}
	}
	return out
}

func (s *Service) holdObservationReady(e *holdEvaluation, complete bool) bool {
	out, r, deadline := &e.Result, e.Run, e.Record.Deadline
	final := terminal(r.Status)
	known := r.FinishedAt != nil && !r.FinishedAt.IsZero()
	timely := known && !r.FinishedAt.After(deadline)
	out.HoldsDrained = final && timely && complete
	out.SnapshotNeeded = e.State.Incomplete
	if out.HasHoldNotice() {
		return true
	}
	if final {
		switch {
		case !known:
			out.SnapshotNeeded = true
		case !timely:
			out.TimedOut = !out.SnapshotNeeded
		default:
			out.SnapshotNeeded = !complete
		}
		return true
	}
	if !s.c.Now().Before(deadline) {
		out.TimedOut = !out.SnapshotNeeded
		return true
	}
	return false
}

func mergePendingHolds(state *observationState, live []model.HeldNotice, pending map[string]bool) {
	if len(pending) == 0 {
		return
	}
	rearmPendingHolds(state, pending)
	previous := *state
	state.Saved = live
	mergeSavedHolds(state, previous)
}
