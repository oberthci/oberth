package main

import (
	"encoding/json"
	"fmt"
	"io"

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
