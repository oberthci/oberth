package main

import (
	"github.com/oberthci/oberth/internal/identityname"
	"github.com/oberthci/oberth/internal/stateport"
)

type secretRead struct{ jwt, path, account string }

// The admission's withheld decision remains binding when another path gives
// this Pod the same step account. No live policy or forge read occurs here.
func withheldSecret(run stateport.Run, request secretRead) bool {
	kind := identityname.StepCI
	if run.Release {
		kind = identityname.Step
	}
	for _, grant := range run.Admission.Grants {
		if grant.Kind != "secret" || grant.Path != request.path || grant.WithheldReason == "" {
			continue
		}
		account, err := identityname.Name(grant.Key(), kind)
		if err != nil || account == request.account || run.Admission.Identity.Pipeline.Name == request.account {
			return true
		}
	}
	return false
}
