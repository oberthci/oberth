package service_test

import (
	"encoding/json"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// Existing action-selection fixtures also pin the CLI projection of those calls.
func nextTestText(next *stepmodel.NextStep) string {
	return apicontract.CommandForm(next, apicontract.Definitions(apicontract.Bindings{}))
}

func eventTestText(next *stepmodel.NextStep) string {
	if next == nil {
		return ""
	}
	args, _ := json.Marshal(next.Arguments)
	return next.Name + " " + string(args)
}
