package main

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func waitHoldKey(h model.HeldNotice) string {
	return h.ContinuationKey()
}

func (a application) currentWaitHolds(ctx context.Context, deadline time.Time, session *flowSession, id string) (json.RawMessage, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, deadline.Add(30*time.Second).Sub(a.config.Time()))
	defer cancel()
	row, _, _ := findCommand(commands(), []string{"run", "hold", "list"})
	input, _ := json.Marshal(apicontract.RunHoldListArgs{ID: id})
	return session.callRead(ctx, remoteCall{definition: row.definition, input: input})
}

func (a application) nextHoldCommand(data json.RawMessage, resume bool, previous []string, taskID string) error {
	var result apicontract.WaitResult
	if err := json.Unmarshal(data, &result); err != nil {
		return err
	}
	if result.Run == nil || !result.HasHoldNotice() {
		return nil
	}
	if err := renderHoldEnds(a.out, result.HoldEnds); err != nil {
		return err
	}
	if resume && !result.TimedOut && result.Run.Status == stepmodel.RunRunning {
		if err := a.renderHeldPickups(result, previous); err != nil {
			return err
		}
	}
	return a.nextHoldContinuation(result, previous, taskID)
}

func (a application) nextHoldContinuation(result apicontract.WaitResult, previous []string, taskID string) error {
	if taskID != "" {
		next := taskHoldContinuationText(result.Run.ID, taskID)
		// The Task heading already shows this call when it is the run's next step.
		if next == eventNextText(result.Run.Next) {
			return nil
		}
		_, err := fmt.Fprintln(a.out, "Next hold: "+next)
		return err
	}
	keys := result.HoldContinuation(previous)
	body, _ := json.Marshal(keys)
	// Quote the opaque keys as one shell argument; node and Pod identities remain whole.
	quoted := commandWord(string(body))
	cursor := ""
	if result.HoldEndCursor > 0 {
		cursor = fmt.Sprintf(" --hold-end-cursor %d", result.HoldEndCursor)
	}
	_, err := fmt.Fprintf(a.out, "Next hold: oberth run wait %s --until held --after-holds %s%s\n", result.Run.ID, quoted, cursor)
	return err
}

func taskHoldContinuationText(id, taskID string) string {
	next := stepmodel.NextCall("run_wait", map[string]any{"id": id, "until": "held", "after_task": taskID})
	return eventNextText(next)
}

func (a application) renderHeldPickups(result apicontract.WaitResult, previous []string) error {
	rendered := slices.Clone(previous)
	for _, h := range result.HeldNotices {
		key := waitHoldKey(h)
		if !h.Actionable || slices.Contains(rendered, key) {
			continue
		}
		rendered = append(rendered, key)
		h.RunID = result.Run.ID
		if err := renderHeldPickup(a.out, h); err != nil {
			return err
		}
	}
	return nil
}

type holdWait struct {
	until    string
	deadline time.Time
	previous []string
}

func (a application) filterWaitHolds(ctx context.Context, session *flowSession, wait holdWait, result *apicontract.WaitResult) (json.RawMessage, bool, error) {
	if defaultWaitEndOnly(wait.until, *result) {
		result.HoldEnds, result.TimedOut = nil, true
	}
	if waitReplyDelivered(*result) {
		data, err := json.Marshal(result)
		return data, false, err
	}
	notices, refused, err := a.currentWaitHolds(ctx, wait.deadline, session, result.Run.ID)
	if err != nil || refused {
		return notices, refused, err
	}
	var page apicontract.HoldPage
	if err := json.Unmarshal(notices, &page); err != nil {
		return nil, false, err
	}
	result.HeldNotices = waitHoldNotices(result.Run.ID, page.Holds, wait.previous)
	result.HoldRefusals = waitHoldRefusals(result.Run.ID, page.Holds, wait.previous)
	if !result.HasHoldNotice() {
		result.TimedOut = true
		if left := wait.deadline.Sub(a.config.Time()); left > 0 && !waitHoldQuiet(*result, page.Holds) {
			if err := a.config.WaitFor(ctx, min(time.Second, left)); err != nil {
				return nil, false, err
			}
		}
	}
	result.AfterHolds = result.HoldContinuation(wait.previous)
	data, err := json.Marshal(result)
	return data, false, err
}

// A live notice needs the current listing before it is shown, even beside an end.
func waitReplyDelivered(r apicontract.WaitResult) bool {
	return r.TimedOut || r.Run == nil || r.Run.Status != stepmodel.RunRunning || len(r.HoldEnds) > 0 && len(r.HeldNotices) == 0
}

func waitHoldEligible(run string, h model.LiveHold) bool {
	return h.BoundTo(run) && !h.ResumePending()
}

func waitHoldNotices(run string, holds []model.LiveHold, previous []string) []model.HeldNotice {
	var notices []model.HeldNotice
	for _, h := range holds {
		if !waitHoldEligible(run, h) || slices.Contains(previous, waitHoldKey(h.HeldNotice)) {
			continue
		}
		notices = append(notices, h.Notice())
	}
	return notices
}

func waitHoldRefusals(run string, holds []model.LiveHold, previous []string) []apicontract.HoldRefusal {
	var refusals []apicontract.HoldRefusal
	for _, h := range holds {
		if !h.Actionable && waitHoldEligible(run, h) && !slices.Contains(previous, waitHoldKey(h.HeldNotice)) {
			refusals = append(refusals, apicontract.HoldRefusal{HeldNotice: h.HeldNotice, Reason: h.Reason, Detail: h.Detail})
		}
	}
	return refusals
}

func waitHoldQuiet(result apicontract.WaitResult, holds []model.LiveHold) bool {
	if result.Run == nil {
		return false
	}
	refused := false
	for _, h := range holds {
		if !waitHoldEligible(result.Run.ID, h) {
			continue
		}
		if h.Actionable {
			return false
		}
		refused = true
	}
	return refused
}

func (o commonOptions) holdWaitProblems(row command, input []byte, problems []string) []string {
	if o.afterHolds == nil {
		return problems
	}
	var q apicontract.RunWaitArgs
	if row.definition.Name != "run_wait" || json.Unmarshal(input, &q) != nil || q.Until != "held" {
		return append(problems, "--after-holds requires run wait --until held")
	}
	return problems
}

func waitShowsHolds(until string, notice bool) bool {
	return until == "held" || until == "" && notice
}
