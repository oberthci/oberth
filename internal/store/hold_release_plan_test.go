package store

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
)

type holdReleasePlanReader struct {
	protocolReader
	query string
}

func (r *holdReleasePlanReader) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	r.query = query
	return r.protocolReader.QueryRowContext(ctx, query, args...)
}

func TestHoldReleaseUsesExactGenerationIndex(t *testing.T) {
	s := testStore(t)
	reader := &holdReleasePlanReader{protocolReader: s.readers}
	_, err := holdRelease(t.Context(), reader, stateport.HoldAction{RunID: "run", NodeID: "node", PodUID: "pod", Cycle: &stateport.AssistCycleChange{Generation: 1, NativeUID: "workflow"}})
	requireOK(t, err)
	plan := queryPlan(t, s, strings.ReplaceAll(reader.query, "?", "1"))
	if !strings.Contains(plan, "resource_id=? AND <expr>=? AND <expr>=? AND <expr>=? AND <expr>=?") || strings.Contains(plan, "TEMP B-TREE") {
		t.Fatal("exact release lookup scans or sorts other generations", plan)
	}
}
