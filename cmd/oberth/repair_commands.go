package main

import (
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func (a application) holdListCommands(data json.RawMessage) error {
	var page apicontract.HoldPage
	if err := json.Unmarshal(data, &page); err != nil {
		return err
	}
	for _, h := range page.Holds {
		if h.Actionable {
			if err := renderHoldResume(a.out, h.HeldNotice); err != nil {
				return err
			}
		}
	}
	return nil
}

func renderHoldResume(out io.Writer, h model.HeldNotice) error {
	return renderNext(out, fmt.Sprintf("oberth run resume %s --step %s --pod-uid %s --hold-generation %d",
		commandWord(h.RunID), commandWord(h.Step), commandWord(h.PodUID), h.Generation))
}

func renderHeldPickup(out io.Writer, h model.HeldNotice) error {
	mode := "exec possible"
	if h.PatchOnly {
		mode = "patch only; no exec"
	}
	if _, err := fmt.Fprintf(out, "Held %s: open_by %s; seconds_after_open %d; %s\n", h.Step, h.OpenBy.Format(time.RFC3339Nano), h.SecondsAfterOpen, mode); err != nil {
		return err
	}
	if h.Guidance != "" {
		if err := writeWrapped(out, h.Guidance); err != nil {
			return err
		}
	}
	if err := renderNext(out, h.FirstCommand); err != nil {
		return err
	}
	return renderHoldResume(out, h)
}
