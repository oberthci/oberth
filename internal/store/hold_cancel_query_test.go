package store

import (
	"strings"
	"testing"
)

func TestCancelOfferQueriesUseIdentityIndexWithoutSort(t *testing.T) {
	s := testStore(t)
	for _, query := range []string{cancelOfferAuditsSQL, cancelOfferClosuresSQL} {
		plan := queryPlan(t, s, strings.ReplaceAll(query, "?", "1"))
		if !strings.Contains(plan, "SEARCH audit USING INDEX assist_audit_cycle") || strings.Contains(plan, "TEMP B-TREE") || strings.Contains(plan, "SCAN audit") {
			t.Fatal("cancellation scans or sorts whole audit history", plan)
		}
	}
	plan := queryPlan(t, s, strings.ReplaceAll(cancelOfferClosuresSQL, "?", "1"))
	if !strings.Contains(plan, "<expr>=? AND <expr>=? AND <expr>=? AND <expr>=?") {
		t.Fatal("closing receipts are not sought by full native identity", plan)
	}
}
