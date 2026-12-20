package app_test

import (
	"context"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/sourcecontract"
)

func TestPrepareHeldCommitRequiresSameAdmission(t *testing.T) {
	f, s, native, old := appResumeFixture(t)
	fix := strings.Repeat("f", 40)
	q := service.ResumeRequest{Run: old, Actor: request().Actor, ID: "resume", Commit: fix}
	bindings, err := s.PrepareHeldCommit(t.Context(), q)
	if err != nil || len(bindings) != 1 || bindings[0].Revision.Commit != fix || native.applied {
		t.Fatal("fresh live admission did not bind fix source", bindings, native.applied, err)
	}
	w := workflow()
	addSource(w, sourcecontract.Descriptor{Version: 1, Kind: sourcecontract.Main})
	for i := range w.Spec.Templates {
		if c := w.Spec.Templates[i].Container; c != nil {
			c.Args = append(c.Args, "changed")
		}
	}
	f.setDocument(w)
	f.d.Source = f.source
	changed, err := app.New(f.d)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = changed.Close(context.Background()) })
	if _, err = changed.PrepareHeldCommit(t.Context(), q); err == nil || native.applied {
		t.Fatal("a changed authored execution was accepted for the old Pod", err)
	}
}
