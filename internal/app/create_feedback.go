package app

import (
	"strings"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func createFeedback(run stateport.Run, e *Refusal) *Refusal {
	remedy := createNextMove(run)
	p := publicerr.New(publicerr.Classify(e).Code(), e.Reason(), remedy, e.cause)
	p.Detail = e.Detail
	e.cause = p
	e.Problems = []admissioncontract.Finding{{Code: "create", Reason: e.Reason(), Remedy: remedy}}
	return e
}

// unknownCreateFeedback keeps the run accepted; the caller's own next move
// waits until startup settles the run.
func unknownCreateFeedback(run stateport.Run, e *Refusal) *Refusal {
	move := createNextMove(run)
	remedy := "After this run settles, " + strings.ToLower(move[:1]) + move[1:]
	if publicerr.CheckMessage(remedy, 120) != nil {
		remedy = "After this run settles, rerun with oberth run rerun " + publicerr.ShellWord(run.ID) + "."
	}
	for i := range e.Problems {
		e.Problems[i].Remedy = remedy
	}
	return e
}

// createNextMove is the caller's own way to start the work again.
func createNextMove(run stateport.Run) string {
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
	return remedy
}
