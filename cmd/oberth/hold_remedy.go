package main

import (
	"encoding/json"
	"fmt"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func cliHoldFact(key string, object map[string]any) any {
	switch key {
	case "next", "first_command", "next_command":
		data, err := json.Marshal(object[key])
		if err == nil && stepmodel.IsNextCall(data) {
			if key == "first_command" {
				return firstCommandText(object[key])
			}
			return nextStepText(object[key])
		}
		return object[key]
	}
	if key != "remedy" {
		return object[key]
	}
	remedy, ok := object[key].(string)
	if !ok {
		return object[key]
	}
	return cliHoldReleaseRemedy(remedy, map[string]any{"id": object["run_id"], "step": object["step"]})
}

func cliHoldReleaseRemedy(remedy string, args map[string]any) string {
	if remedy != "Retry run_hold_release for this step to finish releasing the hold." {
		return remedy
	}
	format := "Retry oberth " + cliWords("run_hold_release") + " %s --step=%s --category=%s."
	values := [3]string{"<id>", "<step>", "<category>"}
	for i, key := range []string{"id", "step", "category"} {
		value, known := args[key].(string)
		if !known || value == "" && key != "step" || safeDisplay(value) != value {
			continue
		}
		candidate := values
		candidate[i] = shellArgument(value)
		if publicerr.CheckMessage(fmt.Sprintf(format, candidate[0], candidate[1], candidate[2]), 120) == nil {
			values = candidate
		}
	}
	return fmt.Sprintf(format, values[0], values[1], values[2])
}
