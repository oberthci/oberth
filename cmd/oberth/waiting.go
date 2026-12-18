package main

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/oberthci/oberth/internal/apicontract"
)

func waitingForArgs(d apicontract.Definition, args any) string {
	input, _ := json.Marshal(args)
	return waitingFor(d, input)
}
func waitingFor(d apicontract.Definition, input json.RawMessage) string {
	var args map[string]any
	_ = json.Unmarshal(input, &args)
	_, seconds := apicontract.TimeoutSeconds(d, input)
	if d.Name == "events_wait" && args["snapshot"] == true {
		return ""
	}
	target := cliWords(d.Name)
	if d.Name == "run_wait" {
		target = "run " + publicText(args["id"])
		state := publicText(args["until"])
		if state == "" {
			target += " to finish or hold (own assisted run)"
		} else {
			target += " to reach " + state
		}
	} else if d.Name == "commit_wait" {
		switch {
		case publicText(args["sha"]) != "":
			target = "CI at " + publicText(args["sha"])
		case publicText(args["ref"]) != "":
			target = "CI at the current commit of " + publicText(args["ref"])
		default:
			target = "the selected run"
		}
	} else if d.Name == "events_wait" {
		target = eventWaitSubject(args)
	} else if d.Name == "promote_status" {
		return "Reading promotion " + publicText(args["id"]) + "."
	} else if id := publicText(args["id"]); id != "" {
		target += " " + id
	}
	return fmt.Sprintf("Waiting up to %ds for %s.", seconds, target)
}

func eventWaitSubject(args map[string]any) string {
	kinds, _ := args["kinds"].([]any)
	for _, kind := range kinds {
		if kind == "release.published" {
			return "the publication receipt"
		}
	}
	return "new authorized events"
}

func writeWaitDiagnostic(out io.Writer, line string) error {
	if line == "" {
		return nil
	}
	return writeWrapped(out, line)
}
