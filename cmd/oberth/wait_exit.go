package main

import (
	"encoding/json"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func resultExitCode(tool string, data json.RawMessage) int {
	switch tool {
	case "run_hold_exec":
		var result apicontract.ExecResult
		if json.Unmarshal(data, &result) != nil || result.ExitCode != 0 {
			return 1
		}
		return 0
	case "run_patch":
		var result apicontract.RunPatch
		if json.Unmarshal(data, &result) != nil || !result.Available {
			return 1
		}
		return 0
	case "run_wait":
	default:
		return 0
	}
	var result apicontract.WaitResult
	if json.Unmarshal(data, &result) != nil {
		return 1
	}
	if result.Run != nil && (result.Run.Status == stepmodel.RunFailed || result.Run.Status == stepmodel.RunCancelled) {
		return 1
	}
	return 0
}
