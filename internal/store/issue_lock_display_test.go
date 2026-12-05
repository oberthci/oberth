package store

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestIssueLockDisplayStoresOnlyMask(t *testing.T) {
	t.Parallel()
	s := testStore(t)
	v := manualIssue(t, s)
	head := independentHead(t, s.readers)
	a := stateport.Action{Actor: "operator"}
	q := stateport.IssueLockRequest{ID: v.ID, Owner: a.Actor,
		Display: model.IssueLockDisplay{Vendor: "chatgpt", Host: "node-1", Account: "alice@example.com"}}
	requireCode(t, s.ChangeIssueLock(t.Context(), a, q), publicerr.InvalidInput)
	if independentHead(t, s.readers) != head {
		t.Fatal("unmasked refusal entered the audit")
	}
	q.Display.Account = "al*@ex*.com"
	requireOK(t, s.ChangeIssueLock(t.Context(), a, q))
	var stored, audit string
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT value FROM issues WHERE id=?`, v.ID).Scan(&stored))
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT details FROM audit WHERE action='issue.lock' AND resource_id=?`, formatID(v.ID)).Scan(&audit))
	for _, data := range []string{stored, audit} {
		if !strings.Contains(data, q.Display.Account) || strings.Contains(data, "alice@example.com") {
			t.Fatal("durable lock must contain only the mask")
		}
	}
	var got model.Issue
	requireOK(t, json.Unmarshal([]byte(stored), &got))
	if got.Lock == nil || got.Lock.Vendor != q.Display.Vendor || got.Lock.Host != q.Display.Host || got.Lock.Account != q.Display.Account || got.Lock.Owner != a.Actor {
		t.Fatal("stored JSON lost the lock display", got.Lock)
	}
}
