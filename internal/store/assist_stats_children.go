package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// Load only the cycle fields used by aggregation, excluding patch file lists.
func (r *statsRead) cycles(ctx context.Context, f *stateport.AssistStatsRun) error {
	value := `json_object('NodeID',node_id,'PodUID',pod_uid,'NativeUID',native_uid,'Generation',hold_generation,
 'Step',step,'Actor',actor,'Sequence',seq,'StartedAt',started_at,'FinishedAt',finished_at,
 'Outcome',outcome,'Cause',cause,'Patch',json_object('State',patch_state,'Digest',patch_digest))`
	query := "SELECT " + statsPayload(value) + " FROM assist_cycles WHERE run_id=? ORDER BY seq LIMIT ?"
	return r.rows(ctx, query, []any{f.Run.ID, stateport.AssistStatsRowCap + 1}, func(raw string) error {
		var c model.AssistCycle
		if err := json.Unmarshal([]byte(raw), &c); err != nil {
			return undecodable(cycleRecord, err)
		}
		f.Cycles = append(f.Cycles, c)
		return nil
	})
}

func (r *statsRead) nodes(ctx context.Context, f *stateport.AssistStatsRun) error {
	if len(f.Cycles) == 0 {
		return nil
	}
	ids := make([]string, 0, len(f.Cycles))
	for _, c := range f.Cycles {
		ids = append(ids, c.NodeID)
	}
	query := "SELECT " + statsPayload("value") + " FROM nodes WHERE run_id=? AND node_id IN (SELECT value FROM json_each(?)) ORDER BY node_id LIMIT ?"
	return r.rows(ctx, query, []any{f.Run.ID, encode(ids), stateport.AssistStatsRowCap + 1}, func(raw string) error {
		n, err := decodeNode(raw)
		if err != nil {
			return undecodable(nodeRecord, err)
		}
		f.Nodes = append(f.Nodes, n)
		return nil
	})
}

func (r *statsRead) audits(ctx context.Context, f *stateport.AssistStatsRun) error {
	value := `json_object('ID',id,'Details',details,'At',created_at)`
	query := "SELECT " + statsPayload(value) + " FROM audit INDEXED BY assist_audit_cycle WHERE resource_type='run' AND action='run.assist' AND resource_id=? LIMIT ?"
	return r.rows(ctx, query, []any{f.Run.ID, stateport.AssistStatsRowCap + 1}, func(raw string) error {
		var row struct {
			ID      int64
			Details string
			At      time.Time
		}
		if err := json.Unmarshal([]byte(raw), &row); err != nil {
			return undecodable(auditRecord, err)
		}
		v := stateport.AssistStatsAudit{At: row.At}
		if err := json.Unmarshal([]byte(row.Details), &v.HoldAudit); err != nil {
			return undecodable(auditRecord, err)
		}
		v.ID = row.ID
		f.Audits = append(f.Audits, v)
		return nil
	})
}

func (r *statsRead) rows(ctx context.Context, query string, args []any, add func(string) error) error {
	rows, err := r.tx.QueryContext(ctx, query, args...)
	if err != nil {
		return databaseError(err)
	}
	defer rows.Close()
	for range stateport.AssistStatsRowCap {
		if !rows.Next() {
			return databaseError(rows.Err())
		}
		var raw string
		if err = rows.Scan(&raw); err != nil {
			return databaseError(err)
		}
		if err = r.budget.take(raw); err != nil {
			return err
		}
		if err = add(raw); err != nil {
			return err
		}
	}
	if rows.Next() {
		return fmt.Errorf("run evidence rows: %w", errStatsBudget)
	}
	return databaseError(rows.Err())
}

func (r *statsRead) holdEnds(ctx context.Context, f *stateport.AssistStatsRun) error {
	query := "SELECT coalesce(" + statsPayload("json_extract(value,'$.data')") + ",'') FROM events INDEXED BY event_run WHERE json_extract(value,'$.run_id')=? AND kind='run.hold_ended' ORDER BY id LIMIT ?"
	return r.rows(ctx, query, []any{f.Run.ID, stateport.AssistStatsRowCap + 1}, func(raw string) error {
		var end model.HoldEnd
		if err := json.Unmarshal([]byte(raw), &end); err != nil {
			return undecodable(eventRecord, err)
		}
		f.HoldEnds = append(f.HoldEnds, end)
		return nil
	})
}
