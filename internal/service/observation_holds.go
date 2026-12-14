package service

import (
	"context"
	"crypto/sha256"
	"encoding/base32"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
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

func heldIdentity(h model.HeldNotice) string {
	identity, _ := json.Marshal([]string{h.RunID, h.Step, h.NodeID, h.PodUID, fmt.Sprint(h.Generation)})
	return fmt.Sprintf("%x", sha256.Sum256(identity))
}

func (s *Service) observedLiveHolds(ctx context.Context, r stateport.Run) ([]model.HeldNotice, bool) {
	if !r.Origin.AssistRequested {
		return nil, false
	}
	rows, err := s.liveHolds(ctx, r)
	if err != nil {
		return nil, true
	}
	out := []model.HeldNotice{}
	incomplete := false
	for _, h := range rows {
		if h.AvailabilityUnknown {
			incomplete = true
			continue
		}
		if len(out) == heldIdentities {
			incomplete = true
			break
		}
		out = append(out, h.HeldNotice)
	}
	return out, incomplete
}

type holdContinuation struct {
	State observationState
	ID    string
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
		return state, err
	}
	if err := s.authorizeObservation(ctx, a, old, previous); err != nil {
		return state, err
	}
	if !s.c.Now().Before(old.Expires) {
		state.Incomplete = true
		return state, nil
	}
	if previous.Until == "held" {
		state.Cursor, state.Delivered = previous.Cursor, slices.Clone(previous.Delivered)
	}
	mergeSavedHolds(&state, previous)
	return state, nil
}

func sameObservationRun(old, current stateport.ObservationRecord) bool {
	return old.Target == current.Target && old.Repo == current.Repo && (old.Tool == "run_wait" || old.Tool == "commit_wait")
}

func mergeSavedHolds(state *observationState, previous observationState) {
	state.Incomplete = state.Incomplete || previous.Incomplete
	state.IncompleteReported = previous.IncompleteReported
	seen := map[string]bool{}
	saved := []model.HeldNotice{}
	for _, h := range append(state.Saved, previous.Saved...) {
		identity := heldIdentity(h)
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
	Record *stateport.ObservationRecord
	State  *observationState
	Run    stateport.Run
	Result apicontract.WaitResult
}

func (s *Service) evaluateHoldObservation(ctx context.Context, e holdEvaluation) (any, bool, error) {
	v, state := e.Record, e.State
	page, err := s.c.Events.Events(ctx, stateport.EventFilter{Repositories: []string{v.Repo}, RunIDs: []string{v.Target}, Kinds: []model.EventKind{model.EventRunHeld}, After: state.Cursor, Limit: 500, InitialHistory: true})
	if err != nil {
		return nil, false, err
	}
	state.Incomplete = state.Incomplete || page.Gap
	live, unknown := s.observedLiveHolds(ctx, e.Run)
	state.Incomplete = state.Incomplete || unknown
	e.Result.HeldNotices = []model.HeldNotice{}
	blocked := accountHoldPage(page, &e)
	remaining := append(slices.Clone(state.Saved), live...)
	sort.Slice(remaining, func(i, j int) bool { return heldIdentity(remaining[i]) < heldIdentity(remaining[j]) })
	for _, h := range remaining {
		if !accountHold(state, &e.Result, h, v.Deadline) {
			blocked = true
		}
	}
	complete := !page.HasMore && !blocked && !state.Incomplete
	ready := s.holdObservationReady(&e, complete)
	for i := range e.Result.HeldNotices {
		e.Result.HeldNotices[i].Step = e.Run.StepNames().StepSelector(e.Result.HeldNotices[i].Step)
	}
	return e.Result, ready, nil
}

func accountHoldPage(page model.EventPage, e *holdEvaluation) bool {
	blocked := false
	for _, event := range page.Events {
		var h model.HeldNotice
		if json.Unmarshal(event.Data, &h) != nil || h.RunID != e.Record.Target {
			e.State.Incomplete = true
			blocked = true
			continue
		}
		if !accountHold(e.State, &e.Result, h, e.Record.Deadline) {
			blocked = true
		}
		if !blocked {
			e.State.Cursor = event.ID
		}
	}
	if !blocked {
		e.State.Cursor = page.NextAfterID
	}
	return blocked
}

func accountHold(state *observationState, out *apicontract.WaitResult, h model.HeldNotice, deadline time.Time) bool {
	identity := heldIdentity(h)
	if slices.Contains(state.Delivered, identity) {
		return true
	}
	if h.HeldSince.IsZero() || len(state.Delivered) == heldIdentities {
		state.Incomplete = true
		return false
	}
	if h.HeldSince.After(deadline) || len(out.HeldNotices) == heldPage {
		return false
	}
	state.Delivered = append(state.Delivered, identity)
	out.HeldNotices = append(out.HeldNotices, h)
	return true
}

func (s *Service) holdObservationReady(e *holdEvaluation, complete bool) bool {
	out, r, deadline := &e.Result, e.Run, e.Record.Deadline
	final := terminal(r.Status)
	known := r.FinishedAt != nil && !r.FinishedAt.IsZero()
	timely := known && !r.FinishedAt.After(deadline)
	out.HoldsDrained = final && timely && complete
	out.SnapshotNeeded = e.State.Incomplete
	if len(out.HeldNotices) > 0 {
		e.State.IncompleteReported = out.SnapshotNeeded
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
	if e.State.Incomplete && !e.State.IncompleteReported {
		e.State.IncompleteReported = true
		return true
	}
	return false
}
