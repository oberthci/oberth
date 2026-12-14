package store

// Native start times are not ordered by acceptance sequence. julianday also
// normalizes historical RFC3339 timestamps with different fractional precision.
const assistStatsTime = `julianday(coalesce(json_extract(summary,'$.started_at'),json_extract(summary,'$.created_at')))`
