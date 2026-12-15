package main

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func (row command) supportsEventFollow() bool {
	return row.definition.Name == "events_wait" && !row.raw
}

func (s *flowSession) followEvents(input []byte) error {
	args, err := standingWatchArgs(input)
	if err != nil {
		return err
	}
	for {
		page, err := s.remote.ObserveEvents(s.ctx, args)
		if err != nil {
			return err
		}
		if page.Gap {
			return flowError("contract", nil)
		}
		if err := s.app.renderEventLines(page); err != nil {
			return err
		}
		args.AfterID = new(page.NextAfterID)
		args.Snapshot = false
	}
}

func standingWatchArgs(input []byte) (apicontract.EventsWaitArgs, error) {
	var args apicontract.EventsWaitArgs
	if err := json.Unmarshal(input, &args); err != nil {
		return args, err
	}
	var supplied map[string]json.RawMessage
	_ = json.Unmarshal(input, &supplied)
	if supplied["own"] != nil && !args.Own {
		return args, usageProblems{"--follow observes owned CI facts; omit --own=false."}
	}
	args.Own = true
	kinds := model.StandingWatchKinds()
	if len(args.Kinds) == 0 {
		args.Kinds = kinds
	}
	for _, kind := range args.Kinds {
		if !slices.Contains(kinds, kind) {
			return args, usageProblems{"--follow accepts only CI fact kinds."}
		}
	}
	if args.TimeoutS == 0 {
		args.TimeoutS = 86400
	}
	return args, nil
}

func (a application) renderEventLines(page apicontract.EventResult) error {
	for _, e := range page.Events {
		if _, err := fmt.Fprintf(a.out, "%s; next: %s\n", e.Summary, e.NextCommand); err != nil {
			return err
		}
	}
	_, err := fmt.Fprintf(a.out, "next_after_id: %d\n", page.NextAfterID)
	return err
}
