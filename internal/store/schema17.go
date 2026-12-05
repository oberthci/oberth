package store

// Native start times are not ordered by acceptance sequence. julianday also
// normalizes historical RFC3339 timestamps with different fractional precision.
const assistStatsTime = `julianday(coalesce(json_extract(summary,'$.started_at'),json_extract(summary,'$.created_at')))`

const assistStatsIndexes = `
CREATE INDEX assist_stats_window ON runs(` + assistStatsTime + `,sequence);
CREATE INDEX assist_refusal_time ON audit(created_at,resource_id)
 WHERE resource_type='run' AND action='run.assist' AND json_extract(details,'$.RefusalReason') IS NOT NULL;
`
