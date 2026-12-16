package main

import (
	"encoding/json"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func nextStepText(value any) string {
	var next *stepmodel.NextStep
	data, err := json.Marshal(value)
	if err != nil || json.Unmarshal(data, &next) != nil {
		return ""
	}
	definitions := []apicontract.Definition{}
	for _, row := range commands() {
		definitions = append(definitions, row.definition)
	}
	return apicontract.CommandForm(next, definitions)
}

func eventNextText(next *stepmodel.NextStep) string {
	if next == nil {
		return ""
	}
	if next.Name == "run_patch" && next.Message == "Commit the patch and push without assist." {
		return "commit the patch and push without assist"
	}
	// Follow output historically names the event's tool and JSON arguments.
	args, _ := json.Marshal(next.Arguments)
	return next.Name + " " + string(args)
}
