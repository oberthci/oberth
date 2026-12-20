package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
)

func TestAuditReadsCompleteByteLimitedHistory(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		a, _, _ := repositoryKeyFixture(t)
		db := a.owner.c.store
		// The newest large records force the first byte cut. Enough small
		// records follow for the next page to hit the CLI's count limit.
		const count = 107
		seedAuditHistory(t, db, count)
		want, err := db.AdministrativeAudit(t.Context(), nil, stateport.AdministrativeFilter{Limit: 200})
		if err != nil || len(want) <= count {
			t.Fatal("fixture did not retain the complete audit chain", len(want), err)
		}
		slices.Reverse(want)
		svc := repositoryListService(t, a, nil)
		app, out, diagnostic := fixture(t, svc.Bindings())
		assertAuditPagingBoundaries(t, app, out, diagnostic)
		for _, asJSON := range []bool{false, true} {
			out.Reset()
			diagnostic.Reset()
			args := []string{"audit"}
			if asJSON {
				args = append(args, "--json")
			}
			if code := app.run(t.Context(), args); code != 0 {
				t.Fatal("complete audit failed", code, diagnostic.String())
			}
			checkAuditHistory(t, out.String(), want, asJSON)
		}
	})
}

func assertAuditPagingBoundaries(t *testing.T, app application, out, diagnostic *bytes.Buffer) {
	t.Helper()
	if code := app.run(t.Context(), []string{"tool", "audit_list", `{"limit":200}`, "--json"}); code != 0 {
		t.Fatal("bounded raw page failed", code, diagnostic.String())
	}
	var bytePage apicontract.AuditPage
	if err := json.Unmarshal(out.Bytes(), &bytePage); err != nil || len(bytePage.Records) == 0 || len(bytePage.Records) >= 50 || bytePage.NextCursor == "" {
		t.Fatal("audit page did not stop at the byte budget", len(bytePage.Records), bytePage.NextCursor, err)
	}
	out.Reset()
	if code := app.run(t.Context(), []string{"tool", "audit_list", `{"before":` + bytePage.NextCursor + `}`, "--json"}); code != 0 {
		t.Fatal("count-bounded raw page failed", code, diagnostic.String())
	}
	var countPage apicontract.AuditPage
	if err := json.Unmarshal(out.Bytes(), &countPage); err != nil || len(countPage.Records) != 50 || countPage.NextCursor == "" {
		t.Fatal("audit page did not stop at the count limit", len(countPage.Records), countPage.NextCursor, err)
	}
}

func seedAuditHistory(t *testing.T, db *store.Store, count int) {
	t.Helper()
	large := `{"blob":"` + strings.Repeat("x", 100<<10) + `"}`
	for i := range count {
		details := `{"blob":"small"}`
		if i >= count-41 {
			details = large
		}
		if err := db.RecordAction(t.Context(), model.AuditAction{Actor: "operator", Action: "audit.fixture", ResourceType: "installation", ResourceID: fmt.Sprint(i), Details: details}); err != nil {
			t.Fatal(err)
		}
	}
}

func checkAuditHistory(t *testing.T, data string, want []stateport.AuditRecord, asJSON bool) {
	t.Helper()
	if !asJSON {
		var expected strings.Builder
		for _, record := range want {
			fmt.Fprintf(&expected, "%d %s %s\n", record.ID, record.Action, record.ResourceID)
		}
		if data != expected.String() {
			t.Fatal("audit skipped, repeated or reordered records")
		}
		return
	}
	decoder := json.NewDecoder(strings.NewReader(data))
	for _, record := range want {
		var got apicontract.AuditRecord
		expected := apicontract.AuditRecord{AuditAction: record.AuditAction, SHA256: record.SHA256, PreviousSHA256: record.PreviousSHA256}
		if err := decoder.Decode(&got); err != nil || !reflect.DeepEqual(got, expected) {
			t.Fatal("JSON audit lost a complete record or its chain hashes", record.ID, err)
		}
	}
	var extra apicontract.AuditRecord
	if err := decoder.Decode(&extra); err != io.EOF {
		t.Fatal("JSON audit repeated a record or emitted a page envelope", err)
	}
}

func TestAuditNamesOversizedRecordAndOfflineRead(t *testing.T) {
	t.Parallel()
	a, one, two := repositoryKeyFixture(t)
	db := a.owner.c.store
	if err := db.RecordAction(t.Context(), model.AuditAction{Actor: "operator", Action: "audit.fixture", ResourceType: "repository", ResourceID: two.Canonical, Details: `{"blob":"` + strings.Repeat("x", apicontract.ResponseBytes) + `"}`}); err != nil {
		t.Fatal(err)
	}
	_, head, err := db.Audit(t.Context(), 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	svc := repositoryListService(t, a, nil)
	for _, detail := range []bool{false, true} {
		app, _, diagnostic := fixture(t, svc.Bindings())
		args := []string{"audit"}
		if detail {
			args = append(args, "--detail")
		}
		if code := app.run(t.Context(), args); code != 1 {
			t.Fatal("oversized record did not refuse", code)
		}
		text := strings.Join(strings.Fields(diagnostic.String()), " ")
		for _, want := range []string{"Audit record exceeds the reply limit.", fmt.Sprintf("Audit record: %d", head.ID), "verified, restored backup", "sqlite3 -readonly", fmt.Sprintf("WHERE id = %d;", head.ID), "SELECT value FROM payloads WHERE digest"} {
			if !strings.Contains(text, want) {
				t.Fatalf("oversized audit diagnostic lacks %q: %s", want, text)
			}
		}
	}
	app, out, diagnostic := fixtureCaller(t, svc.Bindings(), apicontract.Caller{Actor: actor.Actor{Identity: "operator", AuthMethod: "bearer", Admin: true, Scope: []string{one.Canonical}}, CredentialID: "scoped"})
	if code := app.run(t.Context(), []string{"audit"}); code != 0 || !strings.Contains(out.String(), one.Canonical) || strings.Contains(out.String(), two.Canonical) {
		t.Fatal("hidden oversized record affected scoped audit", code, diagnostic.String())
	}
}
