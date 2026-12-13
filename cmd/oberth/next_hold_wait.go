package main

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func waitHoldKey(h model.HeldNotice) string {
	return h.NodeID + ":" + h.PodUID + ":" + strconv.FormatInt(h.Generation, 10)
}

func (a application) currentWaitHolds(ctx context.Context, deadline time.Time, remote *client.Client, id string) (json.RawMessage, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, deadline.Add(30*time.Second).Sub(a.config.Time()))
	defer cancel()
	row, _, _ := findCommand(commands(), []string{"run", "hold", "list"})
	input, _ := json.Marshal(apicontract.RunHoldListArgs{ID: id})
	return remote.Call(ctx, row.definition, input)
}

func (a application) nextHoldCommand(data json.RawMessage, resume bool) error {
	var result apicontract.WaitResult
	if err := json.Unmarshal(data, &result); err != nil {
		return err
	}
	if result.Run == nil || len(result.HeldNotices) == 0 {
		return nil
	}
	var keys []string
	for _, h := range result.HeldNotices {
		key := waitHoldKey(h)
		if !slices.Contains(keys, key) {
			keys = append(keys, key)
			if resume && !result.TimedOut && result.Run.Status == stepmodel.RunRunning {
				h.RunID = result.Run.ID
				if err := renderHoldResume(a.out, h); err != nil {
					return err
				}
			}
		}
	}
	body, _ := json.Marshal(keys)
	// Quote the opaque keys as one shell argument; node and Pod identities remain whole.
	quoted := commandWord(string(body))
	_, err := fmt.Fprintf(a.out, "Next hold: oberth run wait %s --until held --after-holds %s\n", result.Run.ID, quoted)
	return err
}

type holdWait struct {
	deadline time.Time
	previous []string
}

func (a application) filterWaitHolds(ctx context.Context, remote *client.Client, wait holdWait, result *apicontract.WaitResult) (json.RawMessage, bool, error) {
	if result.TimedOut || result.Run == nil || result.Run.Status != stepmodel.RunRunning {
		data, err := json.Marshal(result)
		return data, false, err
	}
	notices, refused, err := a.currentWaitHolds(ctx, wait.deadline, remote, result.Run.ID)
	if err != nil || refused {
		return notices, refused, err
	}
	var page apicontract.HoldPage
	if err := json.Unmarshal(notices, &page); err != nil {
		return nil, false, err
	}
	var fresh bool
	result.HeldNotices, fresh = waitHoldNotices(page.Holds, wait.previous)
	if !fresh {
		result.TimedOut = true
		if left := wait.deadline.Sub(a.config.Time()); left > 0 {
			if err := a.config.WaitFor(ctx, min(time.Second, left)); err != nil {
				return nil, false, err
			}
		}
	}
	data, err := json.Marshal(result)
	return data, false, err
}

func waitHoldNotices(holds []model.LiveHold, previous []string) ([]model.HeldNotice, bool) {
	var notices []model.HeldNotice
	fresh := false
	for _, h := range holds {
		if !h.Actionable {
			continue
		}
		notices = append(notices, h.HeldNotice)
		fresh = fresh || !slices.Contains(previous, waitHoldKey(h.HeldNotice))
	}
	return notices, fresh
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
