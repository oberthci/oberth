package main

import (
	"cmp"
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

func renderRunHoldTimes(out io.Writer, value any) error {
	holds, _ := value.([]any)
	for _, value := range holds {
		hold, _ := value.(map[string]any)
		step := assistStep(hold["step"])
		if err := renderFact(out, step+" held since", hold["held_since"]); err != nil {
			return err
		}
		if err := renderFact(out, step+" first offered", hold["offered_at"]); err != nil {
			return err
		}
		if err := renderFact(out, step+" hold ends", hold["end"]); err != nil {
			return err
		}
		people, _ := hold["participants"].([]any)
		for _, value := range people {
			p, _ := value.(map[string]any)
			label := cmp.Or(publicText(p["label"]), "agent")
			if host := publicText(p["host"]); host != "" {
				label += "@" + host
			}
			if err := renderFact(out, step+" "+label+" session ended", p["ended_at"]); err != nil {
				return err
			}
		}
	}
	return nil
}

// One line names the step, which of the three ends it was, and who took part.
func renderHoldEnds(out io.Writer, ends []model.HoldEnd) error {
	for _, end := range ends {
		line := fmt.Sprintf("Hold ended %s: %s", end.Step, end.Outcome)
		if end.Category != "" {
			line += ", " + end.Category
		}
		if end.Reason != "" {
			line += ": " + end.Reason
		}
		if end.ExitCode != nil {
			line += fmt.Sprintf("; command exited with code %d", *end.ExitCode)
		}
		for _, p := range end.Participants {
			line += "; " + p.Display()
			for _, action := range []string{"looked", "claimed", "exec", "patched", "resumed", "released"} {
				if at, ok := p.Actions[action]; ok {
					line += " " + action + " " + at.UTC().Format(time.RFC3339Nano)
				}
			}
		}
		if err := writeWrapped(out, line); err != nil {
			return err
		}
	}
	return nil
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
	if err := renderNext(out, firstCommandText(h.FirstCommand)); err != nil {
		return err
	}
	return renderHoldResume(out, h)
}
