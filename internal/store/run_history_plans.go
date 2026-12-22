package store

import "strings"

// A page often repeats the same admitted plan. Project each distinct plan and
// failed-step/qualification group once in this statement's snapshot, then join its advice back
// to the selected rows. Full original inputs still supply each retained key.
func runHistoryPlanFacts(entries, advice string) (facts, join, reason string) {
	const failedStep = "json_extract(runs.summary,'$.failure.failed_step')"
	shared := strings.NewReplacer(entries, "plans.entries", failedStep, "plans.failed_step").Replace(advice)
	facts = `, advice_inputs AS MATERIALIZED (
SELECT DISTINCT ` + entries + ` AS entries,` + failedStep + ` AS failed_step,runs.status='passed' AS qualified FROM admitted AS runs
), advice_facts AS MATERIALIZED (
SELECT entries,failed_step,qualified,` + shared + ` AS advice,CASE WHEN qualified THEN ` + strings.Replace(runPlanReasonQuery, "jsonb_each(runs.admission,'$.plan.entries')", "jsonb_each(plans.entries)", 1) + ` END AS reason FROM advice_inputs AS plans)`
	join = " CROSS JOIN advice_facts AS plans ON plans.entries IS " + entries + " AND plans.failed_step IS " + failedStep + " AND plans.qualified=(runs.status='passed')"
	reason = `CASE WHEN json_type(runs.advice_body,'$.plan.entries')='array' THEN
coalesce(CASE WHEN runs.status='passed' THEN plans.reason END,json_extract(runs.summary,'$.display_reason'),'')
ELSE ` + runDisplayReasonQuery + ` END`
	return facts, join, reason
}
