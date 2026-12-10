package store

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestStoredPublicationNativeDetailIsPrivate(t *testing.T) {
	s := testStore(t)
	atomicRepository(t, s)
	p := model.Publication{ID: "private-publication", Repo: "origin/team/repo", Ref: "refs/heads/main", Actor: "operator", ObjectSHA: strings.Repeat("a", 40)}
	a := stateport.Action{Actor: p.Actor}
	requireOK(t, s.PreparePublication(t.Context(), a, stateport.PublicationIntent{Publication: p}))
	_, err := s.writer.ExecContext(t.Context(), `UPDATE publications SET value=json_remove(json_set(value,'$.detail',?),'$.public_detail') WHERE id=?`, "private-native-SENTINEL", p.ID)
	requireOK(t, err)
	checkStoredPublicationDiagnostic(t, s, p.ID)
	// Rewriting other evidence must retain the diagnostic's public/private split.
	_, err = s.BindPublication(t.Context(), a, p.ID, "")
	requireOK(t, err)
	checkStoredPublicationDiagnostic(t, s, p.ID)
	rows, err := s.PendingPublications(t.Context(), stateport.RecordFilter{Limit: 10})
	requireOK(t, err)
	if len(rows) != 1 {
		t.Fatal("publication disappeared", rows)
	}
	body, err := json.Marshal(rows)
	requireOK(t, err)
	if strings.Contains(string(body), "SENTINEL") {
		t.Fatal("publication list publishes stored native diagnostics")
	}
	started, err := s.StartPublicationAttempt(t.Context(), a, stateport.PublicationAttempt{ID: p.ID})
	requireOK(t, err)
	requireOK(t, s.SettlePublication(t.Context(), a, stateport.PublicationResult{ID: p.ID, Attempt: started.Attempts, Detail: "A deliberate public diagnosis."}))
	current, err := s.Publication(t.Context(), p.ID)
	requireOK(t, err)
	if current.Detail != "A deliberate public diagnosis." || current.OperatorDetail != "" {
		t.Fatal("new outcome retained stale private evidence or lost its public diagnosis", current)
	}
}

func checkStoredPublicationDiagnostic(t *testing.T, s *Store, id string) {
	t.Helper()
	p, err := s.Publication(t.Context(), id)
	requireOK(t, err)
	body, err := json.Marshal(p)
	requireOK(t, err)
	if strings.Contains(p.Detail, "SENTINEL") || strings.Contains(string(body), "SENTINEL") {
		t.Fatal("stored native diagnostic remains public")
	}
	if p.OperatorDetail != "private-native-SENTINEL" || !strings.Contains(p.Detail, "operator") {
		t.Fatal("operator evidence or safe guidance lost", p)
	}
}

func TestNewPublicationDoesNotTrustSuppliedAttemptEvidence(t *testing.T) {
	s := testStore(t)
	atomicRepository(t, s)
	p := model.Publication{ID: "fresh-private-evidence", Repo: "origin/team/repo", Ref: "refs/heads/main", Actor: "operator", ObjectSHA: strings.Repeat("a", 40), CIAfter: 999, Attempted: true}
	requireOK(t, s.PreparePublication(t.Context(), stateport.Action{Actor: p.Actor}, stateport.PublicationIntent{Publication: p}))
	got, err := s.Publication(t.Context(), p.ID)
	requireOK(t, err)
	if got.CIAfter != 0 || got.Attempted {
		t.Fatal("new publication trusted caller-supplied attempt evidence", got.CIAfter, got.Attempted)
	}
}
