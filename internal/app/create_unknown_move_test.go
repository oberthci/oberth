package app_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/stepmodel"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

// An unknown create on a push with an explicit Workflow file prints the same
// file selector that the settled refusal prints, so following it after
// settlement starts the same Workflow.
func TestUnknownCreateNextMoveKeepsWorkflowFile(t *testing.T) {
	f, s, n := failedCreateFixture(t)
	n.CreateError = apierrors.NewInternalError(errors.New("etcdserver: request timed out"))
	r := receive()
	r.Source, r.Updates[0].Run, r.Updates[0].Request.File = f.source, true, ".oberth/walk.yaml"
	_, err := s.Gate(t.Context(), r)
	landedOK(t, err)
	out, err := s.Deliver(t.Context(), r)
	landedOK(t, err)
	row, err := f.runs.Run(t.Context(), "r1")
	landedOK(t, err)
	lines := strings.Join(out.Lines(), "\n")
	if row.Status != stepmodel.RunQueued || out.Outcomes[0].State != "accepted" || n.Posts != 1 || !strings.Contains(lines, "Workflow create outcome unknown") {
		t.Fatal("fixture did not leave an unknown create accepted", row.Status, out.Outcomes[0].State, n.Posts, lines)
	}
	if !strings.Contains(lines, "fix: After this run settles, push a new commit with -o oberth.run=1 -o 'oberth.file=.oberth/walk.yaml'.") {
		t.Fatal("unknown-outcome next move lost the explicit Workflow file", lines)
	}
}
