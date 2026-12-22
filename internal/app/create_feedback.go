package app

import (
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func createFeedback(run stateport.Run, e *Refusal) *Refusal {
	remedy := "Rerun with oberth run rerun " + publicerr.ShellWord(run.ID) + "."
	if run.Release {
		remedy = "Ask an administrator to rerun with oberth run rerun " + publicerr.ShellWord(run.ID) + "."
	}
	if run.Origin.Trigger == model.TriggerBranch && run.Origin.RerunOf == "" {
		remedy = "Push a new commit with -o oberth.run=1"
		if file := run.Origin.RequestedFile; file != "" {
			remedy += " -o " + publicerr.ShellWord("oberth.file="+file)
		}
		remedy += "."
	}
	// An unusually long explicit selector still has a bounded, exact rerun action.
	if publicerr.CheckMessage(remedy, 120) != nil {
		remedy = "Rerun with oberth run rerun " + publicerr.ShellWord(run.ID) + "."
	}
	p := publicerr.New(publicerr.Classify(e).Code(), e.Reason(), remedy, e.cause)
	p.Detail = e.Detail
	e.cause = p
	e.Problems = []admissioncontract.Finding{{Code: "create", Reason: e.Reason(), Remedy: remedy}}
	return e
}
