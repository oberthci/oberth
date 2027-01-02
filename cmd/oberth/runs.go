package main

import (
	"fmt"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"io"
	"slices"
	"strings"
)

func publicText(value any) string { text, _ := value.(string); return text }
func renderRuns(out io.Writer, runs []any, page map[string]any, o commonOptions) error {
	if len(runs) == 0 {
		return writeWrapped(out, "no runs")
	}
	rows, err := runTableRows(out, runs)
	if err != nil {
		return err
	}
	if err := renderTable(out, rows); err != nil {
		return err
	}
	if o.detail {
		for _, row := range runs {
			if err := renderRun(out, row.(map[string]any), true); err != nil {
				return err
			}
		}
	}

	if cursor := publicText(page["next_cursor"]); cursor != "" {
		command, err := runListNextCommand(cursor, o.input)
		if err != nil {
			return err
		}
		return writeWrapped(out, "Next page: "+command)
	}
	return nil
}

func runTableRows(out io.Writer, runs []any) ([][]string, error) {
	rows := [][]string{{"ID", "STATUS", "REF", "REASON"}}
	for _, row := range runs {
		run, ok := row.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("invalid run row")
		}
		id := publicText(run["id"])
		ref := strings.TrimPrefix(publicText(run["ref"]), "refs/heads/")
		reason := displayReason(out, publicText(run["display_reason"]))
		if file := publicText(run["selected_file"]); file != "" {
			if run["schedule_skipped"] == true {
				reason += " · " + file + " selected"
			} else {
				reason = strings.TrimSuffix(file+" selected · "+reason, " · ")
			}
		}
		rows = append(rows, []string{id, publicText(run["status"]), ref, reason})

	}
	return rows, nil
}
func renderRun(out io.Writer, run map[string]any, detail bool) error {
	if detail {
		run = runTimingDetailView(run)
	}
	if err := renderRunHeading(out, run); err != nil {
		return err
	}
	if err := renderRunFindings(out, run); err != nil {
		return err
	}
	if err := renderRunFacts(out, run, detail); err != nil {
		return err
	}
	if err := renderRunAdvisory(out, run); err != nil {
		return err
	}
	if detail {
		if err := renderFacts(out, "detail", run["detail"], true); err != nil {
			return err
		}
	}
	if err := renderFailure(out, run, detail); err != nil {
		return err
	}
	steps, _ := run["steps"].([]any)
	if len(steps) == 0 {
		return nil
	}
	if err := renderSteps(out, steps, detail); err != nil {
		return err
	}
	if err := renderRunHoldTimes(out, run["holds"]); err != nil {
		return err
	}

	return writeWrapped(out, "Logs: oberth log "+publicText(run["id"]))
}

func renderRunAdvisory(out io.Writer, run map[string]any) error {
	if advisory := publicText(run["advisory"]); advisory != "" {
		return writeWrapped(out, advisory)
	}
	return nil
}

func renderRunHeading(out io.Writer, run map[string]any) error {
	heading := "Run " + publicText(run["id"]) + "  " + publicText(run["status"])
	if run["schedule_skipped"] == true {
		heading += " · " + displayReason(out, publicText(run["display_reason"]))
	}
	if err := writeWrapped(out, heading); err != nil {
		return err
	}
	return renderNext(out, nextStepText(run["next"]))
}

func renderNext(out io.Writer, next string) error {
	if next == "" {
		return nil
	}
	command, remark := strings.ReplaceAll(safeDisplay(next), "\n", " "), ""
	if _, agent := out.(agentDisplayWriter); !agent {
		command, remark = cliNext(command)
	}
	if _, err := fmt.Fprintln(out, "next: "+command); err != nil {
		return err
	}
	if remark != "" {
		_, err := fmt.Fprintln(out, remark)
		return err
	}
	return nil
}

// cliNext separates the server's command from its human-facing annotation.
func cliNext(next string) (string, string) {
	split := nextCommentStart(next)
	if split < 0 {
		return next, ""
	}
	command, remark := next[:split], strings.TrimSpace(next[split+2:])
	if command == "git push oberth HEAD" && strings.HasPrefix(remark, "run_resume ") {
		_, estimate, _ := strings.Cut(remark, "; ~")
		var again, total int
		note := ""
		if n, _ := fmt.Sscanf(estimate, "%d/%d steps", &again, &total); n == 2 && again > 0 && total >= again {
			note = fmt.Sprintf("(runs about %d of %d steps again)", again, total)
		}
		return command + " -o oberth.resume=1", note
	}
	if remark == "commit; push -o oberth.run=1" {
		remark = "then commit it and push with -o oberth.run=1"
	}
	return command, remark
}

func renderRunFindings(out io.Writer, run map[string]any) error {
	findings, _ := run["findings"].([]any)
	for _, value := range findings {
		finding, _ := value.(map[string]any)
		if finding["advisory"] != true {
			continue
		}
		for _, line := range []string{"Warning " + publicText(finding["path"]) + ": " + publicText(finding["reason"]), publicText(finding["remedy"])} {
			if err := writeWrapped(out, strings.ReplaceAll(safeDisplay(line), "\n", " ")); err != nil {
				return err
			}
		}
	}
	return nil
}

// renderRunFacts shows where the run came from beside what it ran; assistance
// is summarized from availability and recorded interventions.
func renderRunFacts(out io.Writer, run map[string]any, detail bool) error {
	if err := renderAssistFacts(out, run, detail); err != nil {
		return err
	}
	for _, key := range []string{"repo", "ref", "selected_file", "commit_sha", "trigger", "schedule_entry", "rerun_of", "actor", "display_reason", "next_step_offset"} {
		if key == "display_reason" && run["schedule_skipped"] == true {
			continue
		}
		if err := renderFacts(out, key, run[key], detail); err != nil {
			return err
		}
	}
	if detail {
		return renderFacts(out, "log_usage", run["log_usage"], true)
	}
	return nil
}

func renderFailure(out io.Writer, run map[string]any, detail bool) error {
	if err := renderFacts(out, "failure", run["failure"], detail); err != nil {
		return err
	}
	if failure, ok := run["failure"].(map[string]any); ok {
		if name := publicText(failure["failed_step_name"]); name != "" {
			if err := writeWrapped(out, "Failed step "+name+": "+displayReason(out, publicText(run["display_reason"]))); err != nil {
				return err
			}
		}
		if step := publicText(failure["failed_step"]); step != "" {
			return writeWrapped(out, "Failed-step logs: oberth log "+commandWord(publicText(run["id"]))+" "+commandWord(step))
		}
	}
	return nil
}

func commandWord(value string) string { return publicerr.ShellWord(value) }

func renderSteps(out io.Writer, steps []any, detail bool) error {
	rows := [][]string{{"STEP", "STATUS", "REASON"}}
	assisted := slices.ContainsFunc(steps, func(value any) bool {
		step, _ := value.(map[string]any)
		return publicText(step["assist_state"]) != ""
	})
	if assisted {
		rows[0] = []string{"STEP", "STATUS", "ASSIST", "REASON"}
	}
	marks := parallelMarks(steps)
	for index, value := range steps {
		step, ok := value.(map[string]any)
		if !ok {
			return fmt.Errorf("invalid step row")
		}
		name := marks[index] + stepName(step)
		row := []string{name, publicText(step["status"])}
		if assisted {
			row = append(row, stepAssistText(step))
		}
		reason := publicText(step["hold_reason"])
		if reason == "" {
			reason = publicText(step["display_reason"])
		}
		rows = append(rows, append(row, displayReason(out, reason)))
	}
	if err := renderTable(out, rows); err != nil {
		return err
	}
	if detail {
		for _, value := range steps {
			if err := renderFacts(out, "Step "+stepName(value.(map[string]any))+" detail", value.(map[string]any)["detail"], true); err != nil {
				return err
			}
		}
	}
	return nil
}

func renderWait(out io.Writer, value map[string]any, detail bool) error {
	if refusals, ok := value["hold_refusals"].([]any); ok && len(refusals) > 0 {
		if err := renderFacts(out, "hold_refusals", refusals, detail); err != nil {
			return err
		}
	}
	if err := renderUnarmedSteps(out, value); err != nil {
		return err
	}
	if timedOut, _ := value["timed_out"].(bool); timedOut {
		if err := writeWrapped(out, "Wait timed out."); err != nil {
			return err
		}
	}
	if run, ok := value["run"].(map[string]any); ok {
		return renderRun(out, run, detail)
	}
	if sha := publicText(value["commit_sha"]); sha != "" {
		return writeWrapped(out, "No run for commit "+sha+".")
	}
	return writeWrapped(out, "No run matched.")
}
func renderPromotion(out io.Writer, value map[string]any, detail bool) error {
	if err := writeWrapped(out, "Promotion "+publicText(value["id"])+"  "+publicText(value["state"])); err != nil {
		return err
	}
	for _, key := range []string{"tested_run_id", "commit_sha", "run_id"} {
		if err := renderFacts(out, key, value[key], detail); err != nil {
			return err
		}
	}
	if id := publicText(value["run_id"]); id != "" {
		return writeWrapped(out, "Next: oberth run wait "+id)
	}
	return nil
}

func stepName(step map[string]any) string {
	if name := publicText(step["name"]); name != "" {
		return name
	}
	return publicText(step["plan_path"])
}

func displayReason(out io.Writer, reason string) string {
	if _, agent := out.(agentDisplayWriter); agent {
		return reason
	}
	return apicontract.HumanReason(reason)
}

func nextCommentStart(next string) int {
	quote := byte(0)
	for i := 0; i < len(next); i++ {
		c := next[i]
		if c == '\\' && quote != '\'' {
			i++
			continue
		}
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '\'' || c == '"' {
			quote = c
		}
		if c == '#' && i > 0 && next[i-1] == ' ' {
			return i - 1
		}
	}
	return -1
}
