package main

import (
	"database/sql"
	"encoding/json"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
)

func assertRepositoryKeyReceiptAudit(t *testing.T, a serverAdministration, r stateport.Repository, fingerprint string) {
	t.Helper()
	rows, _, err := a.owner.c.store.Audit(t.Context(), 0, 200)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, row := range rows {
		if row.Action != "repository.key.record" {
			continue
		}
		count++
		var details map[string]string
		if err := json.Unmarshal([]byte(row.Details), &details); err != nil {
			t.Fatal(err)
		}
		if row.Actor != "system" || row.ResourceType != "repository" || row.ResourceID != r.Canonical || len(details) != 1 || details["fingerprint"] != fingerprint {
			t.Fatal("incorrect public key receipt audit", row)
		}
	}
	if count != 1 {
		t.Fatal("adoption must append exactly one system audit", count)
	}
}

func TestRepositoryDeployKeyLegacyAuditFailure(t *testing.T) {
	t.Parallel()
	for _, first := range []string{"list", "show", "transport"} {
		t.Run(first, func(t *testing.T) { checkLegacyRepositoryKeyAuditFailure(t, first) })
	}
}

func checkLegacyRepositoryKeyAuditFailure(t *testing.T, first string) {
	t.Helper()
	a, r := legacyRepositoryKeyFixture(t)
	_, head, err := a.owner.c.store.Audit(t.Context(), 0, 200)
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", a.owner.c.config.DatabaseFile)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.ExecContext(t.Context(), `CREATE TRIGGER refuse_key_audit BEFORE INSERT ON audit BEGIN SELECT RAISE(ABORT,'audit refused'); END`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		checkLegacyRepositoryKeyUnauditedRead(t, a, r, first)
	}
	fingerprint, err := a.owner.c.store.RepositorySSHKey(t.Context(), r.ID)
	if err != nil || fingerprint != "" {
		t.Fatal("failed audit retained trust", fingerprint, err)
	}
	_, after, err := a.owner.c.store.Audit(t.Context(), 0, 200)
	if err != nil || after != head {
		t.Fatal("failed adoption changed audit head", after, err)
	}
	if _, err := db.ExecContext(t.Context(), `DROP TRIGGER refuse_key_audit`); err != nil {
		t.Fatal(err)
	}
	checkLegacyRepositoryKeyRead(t, a, r, first)
	checkLegacyRepositoryKeyRead(t, a, r, first)
	fingerprint, err = a.owner.c.store.RepositorySSHKey(t.Context(), r.ID)
	if err != nil {
		t.Fatal(err)
	}
	assertRepositoryKeyReceiptAudit(t, a, r, fingerprint)
}

func checkLegacyRepositoryKeyUnauditedRead(t *testing.T, a serverAdministration, r stateport.Repository, first string) {
	t.Helper()
	switch first {
	case "list":
		checkRepositoryIdentityList(t, repositoryListService(t, a, nil), r.Canonical, "")
	case "show":
		if _, err := a.RepositoryIdentity(t.Context(), r, "show"); err == nil {
			t.Error("show accepted a key without its audit")
		}
	case "transport":
		if _, err := a.owner.upstream(t.Context(), r.Canonical); err == nil {
			t.Error("transport accepted a key without its audit")
		}
	}
}
