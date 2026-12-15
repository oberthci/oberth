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

func (a application) nextHoldCommand(data json.RawMessage, resume bool, holds []model.LiveHold, previous []string) error {
	var result apicontract.WaitResult
	if err := json.Unmarshal(data, &result); err != nil {
		return err
	}
	if result.Run == nil || !result.HasHoldNotice() {
		return nil
	}
	rendered := slices.Clone(previous)
	for _, h := range result.HeldNotices {
		key := waitHoldKey(h)
		if !slices.Contains(rendered, key) {
			rendered = append(rendered, key)
			if resume && !result.TimedOut && result.Run.Status == stepmodel.RunRunning && waitHoldActionable(holds, result.Run.ID, key) {
				h.RunID = result.Run.ID
				if err := renderHeldPickup(a.out, h); err != nil {
					return err
				}
			}
		}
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

type holdWait struct {
	deadline time.Time
	previous []string
}

func (a application) filterWaitHolds(ctx context.Context, session *flowSession, wait holdWait, result *apicontract.WaitResult) (json.RawMessage, bool, error) {
	if len(result.HoldEnds) > 0 || result.TimedOut || result.Run == nil || result.Run.Status != stepmodel.RunRunning {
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
	session.waitHolds = page.Holds
	result.HeldNotices = waitHoldNotices(result.Run.ID, page.Holds, wait.previous)
	result.HoldRefusals = waitHoldRefusals(result.Run.ID, page.Holds, wait.previous)
	if len(result.HeldNotices) == 0 {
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

func waitHoldEligible(run string, h model.LiveHold) bool {
	return h.BoundTo(run) && !h.ResumePending()
}

func waitHoldNotices(run string, holds []model.LiveHold, previous []string) []model.HeldNotice {
	var notices []model.HeldNotice
	for _, h := range holds {
		if !waitHoldEligible(run, h) || slices.Contains(previous, waitHoldKey(h.HeldNotice)) {
			continue
		}
		notices = append(notices, h.HeldNotice)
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

func waitHoldActionable(holds []model.LiveHold, run, key string) bool {
	return slices.ContainsFunc(holds, func(h model.LiveHold) bool {
		return h.Actionable && h.BoundTo(run) && waitHoldKey(h.HeldNotice) == key
	})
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
