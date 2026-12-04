package store

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestRerunAuthorityFromImmutableReceive(t *testing.T) {
	for _, admin := range []bool{false, true} {
		name := "delegate"
		if admin {
			name = "admin"
		}
		t.Run(name, func(t *testing.T) {
			s := testStore(t)
			old, input := accepted(t, s, "original")
			requireOK(t, s.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: old.ID, Revision: old.Revision, Status: stepmodel.RunFailed, Restart: true}))
			input.Request.ReceiveID = "rerun"
			input.Request.Actor.Admin = admin
			input.RerunOf = old.ID
			view := input.Prepared.View()
			view.RunID = "rerun"
			prepared, err := admissioncontract.Seal(view)
			requireOK(t, err)
			input.Prepared = prepared
			_, err = acceptForTest(t.Context(), s, input)
			requireOK(t, err)
			var snapshot strings.Builder
			_, err = s.Snapshot(t.Context(), backupOptions(s), &snapshot)
			requireOK(t, err)
			path := filepath.Join(t.TempDir(), "restored.sqlite")
			_, err = backupForTest(t, s).Restore(t.Context(), restoreRequest(s, path), strings.NewReader(snapshot.String()))
			requireOK(t, err)
			restored, err := Open(t.Context(), path, s.options)
			requireOK(t, err)
			defer func() { requireOK(t, restored.Close()) }()
			got, err := restored.Run(t.Context(), "rerun")
			requireOK(t, err)
			if got.RerunAdmin == nil || *got.RerunAdmin != admin {
				t.Fatal("receive lost original rerun authority", got.RerunAdmin)
			}
			clone := got.Clone()
			*clone.RerunAdmin = !admin
			if *got.RerunAdmin != admin {
				t.Fatal("clone changed original authority")
			}
		})
	}
}
