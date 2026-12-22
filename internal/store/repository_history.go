package store

import "strings"

const repositoryPlanIterator = "jsonb_each(CASE WHEN json_type(runs.advice_body,'$.plan.entries')='array' THEN runs.advice_body END,'$.plan.entries')"

type repositoryHistoryProjection struct {
	columns, advice, entries string
}

// Own each converted body once. A linear probe shares advice only when every
// selected plan and failed-step value is exactly equal in this snapshot.
func projectRetainedRepository(page string, view repositoryHistoryProjection, fingerprint, bindings string) string {
	body := "jsonb(" + strings.Replace(runAdviceBody, "THEN runs.admission END", "THEN CAST(runs.admission AS TEXT) END", 1) + ")"
	shared := strings.Replace(view.advice, repositoryPlanIterator, "jsonb_each(sample.entries)", 1)
	shared = strings.ReplaceAll(shared, "runs.", "sample.")
	return `WITH page AS MATERIALIZED (` + page + `), selected AS NOT MATERIALIZED (
SELECT ` + historyPayloadColumns + `,status,admission FROM page CROSS JOIN runs ON runs.sequence=page.page_sequence LIMIT -1 OFFSET 0
), parsed AS MATERIALIZED (
SELECT ` + historyPayloadColumns + `,runs.status,runs.admission IS NOT NULL AS has_admission` + fingerprint + `,` + body + ` AS advice_body
FROM selected AS runs
), plan_sample AS MATERIALIZED (
SELECT failed_step,` + view.entries + ` AS entries FROM parsed AS runs LIMIT 1
), plan_same AS MATERIALIZED (
SELECT sample.*,NOT EXISTS (
 SELECT 1 FROM parsed AS runs WHERE runs.failed_step IS NOT sample.failed_step OR ` + view.entries + ` IS NOT sample.entries
) AS same FROM plan_sample AS sample
), plan_advice AS MATERIALIZED (
SELECT same,CASE WHEN same THEN ` + shared + ` END AS advice FROM plan_same AS sample
), admitted AS MATERIALIZED (
SELECT ` + view.columns + `,has_admission,CASE WHEN plan_facts.same THEN plan_facts.advice ELSE ` + view.advice + ` END AS display_advice,` + bindings + ` AS export_body,
runs.input_type,runs.summary AS raw_summary,runs.input_hash,runs.status FROM parsed AS runs CROSS JOIN plan_advice AS plan_facts
)` + runHistoryExportFacts("runs.export_body") + `
SELECT ` + historyPayloadColumns + `,has_admission,display_advice,coalesce(json_extract(export_facts.main,'$[1]'),''),
input_type,raw_summary,input_hash,status,export_facts.complete
FROM admitted AS runs CROSS JOIN export_facts ON export_facts.body IS runs.export_body`
}
