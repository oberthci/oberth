package store

import "strings"

// Keep wide raw and binary admissions in streaming registers. Only the compact
// display row, its original identity and export bindings enter a temporary table.
func projectRetainedRepository(page, columns, advice, fingerprint, bindings string) string {
	body := "jsonb(" + strings.Replace(runAdviceBody, "THEN runs.admission END", "THEN CAST(runs.admission AS TEXT) END", 1) + ")"
	return `WITH page AS MATERIALIZED (` + page + `), selected AS NOT MATERIALIZED (
SELECT ` + historyPayloadColumns + `,status,admission FROM page CROSS JOIN runs ON runs.sequence=page.page_sequence LIMIT -1 OFFSET 0
), parsed AS NOT MATERIALIZED (
SELECT ` + historyPayloadColumns + `,runs.status,runs.admission IS NOT NULL AS has_admission` + fingerprint + `,` + body + ` AS advice_body
FROM selected AS runs LIMIT -1 OFFSET 0
), admitted AS MATERIALIZED (
SELECT ` + columns + `,has_admission,` + advice + ` AS display_advice,` + bindings + ` AS export_body,
runs.input_type,runs.summary AS raw_summary,runs.input_hash,runs.status FROM parsed AS runs
)` + runHistoryExportFacts("runs.export_body") + `
SELECT ` + historyPayloadColumns + `,has_admission,display_advice,coalesce(json_extract(export_facts.main,'$[1]'),''),
input_type,raw_summary,input_hash,status,export_facts.complete
FROM admitted AS runs CROSS JOIN export_facts ON export_facts.body IS runs.export_body`
}
