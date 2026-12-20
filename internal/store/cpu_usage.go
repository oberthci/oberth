package store

import (
	"context"
	"slices"

	"github.com/oberthci/oberth/internal/stepmodel"
)

const (
	cpuHistorySamples = 5
	cpuHistoryWindow  = 64
)

// The recent runs lead, also after ANALYZE; the timing table is never walked.
const typicalCPUQuery = `WITH measured AS (
 SELECT r.sequence, r.id, json_extract(step.value,'$.name') AS name,
 json_extract(c.value,'$.cpu.cpu_seconds') AS cpu,
 json_extract(c.value,'$.cpu.wall_seconds') AS wall,
 row_number() OVER (PARTITION BY r.id,json_extract(step.value,'$.name') ORDER BY t.path,a.key DESC,c.key DESC) AS sample_rank
 FROM (SELECT id,sequence FROM runs WHERE repo_id=? AND status IN ('passed','failed','cancelled') ORDER BY sequence DESC LIMIT ?) r CROSS JOIN native_steps n ON n.run_id=r.id CROSS JOIN json_each(n.value) step
 CROSS JOIN native_timing t ON t.run_id=r.id AND t.kind='step' AND t.path=json_extract(step.value,'$.plan_path')
 CROSS JOIN json_each(t.value,'$.attempts') a CROSS JOIN json_each(a.value,'$.containers') c
 WHERE json_extract(step.value,'$.status')='passed'
 AND json_extract(step.value,'$.name') IN (SELECT value FROM json_each(?))
 AND json_extract(c.value,'$.name')='main'
 AND json_extract(c.value,'$.cpu.cpu_seconds')>=0 AND json_extract(c.value,'$.cpu.wall_seconds')>0
 ), recent AS (
 SELECT *,row_number() OVER (PARTITION BY name ORDER BY sequence DESC) AS history_rank FROM measured WHERE sample_rank=1
 ) SELECT name,cpu,wall FROM recent WHERE history_rank<=?`

// Bound JSON reads to the most recent finished runs, keeping one
// original-command sample per run/name (first path, latest native attempt).
func (s *Store) TypicalCPU(ctx context.Context, repo int64, names []string) (map[string]float64, error) {
	out := map[string]float64{}
	if len(names) == 0 {
		return out, nil
	}
	rows, err := s.readers.QueryContext(ctx, typicalCPUQuery, repo, cpuHistoryWindow, encode(names), cpuHistorySamples)
	if err != nil {
		return nil, databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	values := map[string][]float64{}
	for rows.Next() {
		var name string
		var usage stepmodel.CPUUsage
		if err := rows.Scan(&name, &usage.CPUSeconds, &usage.WallSeconds); err != nil {
			return nil, databaseError(err)
		}
		if usage.Valid() {
			values[name] = append(values[name], usage.CPUSeconds/usage.WallSeconds)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, databaseError(err)
	}
	for name, samples := range values {
		if len(samples) < cpuHistorySamples {
			continue
		}
		slices.Sort(samples)
		out[name] = samples[len(samples)/2]
	}
	return out, nil
}
