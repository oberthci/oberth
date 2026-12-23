package main

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/oberthci/oberth/internal/stepmodel"
)

func assistSummary(run map[string]any) string {
	number, _ := run["assist_count"].(json.Number)
	count, err := number.Int64()
	if err == nil && count > 0 {
		return fmt.Sprintf("assisted ×%d", count)
	}
	if run["assist_requested"] == true && run["assistance_exclusion"] == nil && !strings.HasSuffix(publicText(run["display_reason"]), "; not evidence") {
		if rows, ok := run["unarmed_steps"].([]any); ok && len(rows) > 0 {
			return "assist requested (unused)"
		}
		return "assist available (unused)"
	}
	return ""
}

func renderOtherOpenHolds(out io.Writer, line string) error {
	if line != "" {
		_, err := fmt.Fprintln(out, "Other open holds: "+line)
		return err
	}
	return nil
}

func renderPatch(out io.Writer, value map[string]any) error {
	if err := writeWrapped(out, fmt.Sprint("Patch ", value["sha256"], " · ", value["bytes"], " bytes")); err != nil {
		return err
	}
	if next, ok := value["next_byte_offset"]; ok {
		if err := writeWrapped(out, fmt.Sprint("Continue with --sha256 ", value["sha256"], " --byte-offset ", next)); err != nil {
			return err
		}
	}
	if err := renderOtherOpenHolds(out, publicText(value["other_open_holds"])); err != nil {
		return err
	}
	_, err := io.WriteString(out, publicText(value["patch"]))
	return err
}

func renderAssistFacts(out io.Writer, run map[string]any, detail bool) error {
	header, _ := run["assistance_header"].(map[string]any)
	if header != nil {
		line := assistanceHeaderLine(run, header)
		if err := writeWrapped(out, line); err != nil {
			return err
		}
	}
	if text := assistSummary(run); text != "" {
		if err := writeWrapped(out, text); err != nil {
			return err
		}
	}
	if err := renderUnarmedSteps(out, run); err != nil {
		return err
	}
	if detail {
		if rows, ok := run["assist_cycles"].([]any); ok {
			for _, row := range rows {
				c := row.(map[string]any)
				if err := writeWrapped(out, assistCycleLine(c)); err != nil {
					return err
				}
			}
		}
	}
	if next, ok := run["next_assist_after"]; ok {
		if err := writeWrapped(out, fmt.Sprint("Next cycles: oberth run get ", run["id"], " --assist-after ", next)); err != nil {
			return err
		}
	}

	return nil
}

func assistanceHeaderLine(run, header map[string]any) string {
	name := header["step_name"]
	if publicText(name) == "" {
		name = header["step"]
	}
	line := publicText(header["reason"]) + " · " + assistStep(name)
	if cause := publicText(header["cause"]); cause != "" {
		line += " (" + cause + ")"
	}
	if header["reason"] != "held" {
		return line
	}
	holds, _ := run["holds"].([]any)
	for _, value := range holds {
		hold, _ := value.(map[string]any)
		if hold["step"] == header["step"] && hold["patch_only"] == true {
			return line + " · patches only"
		}
	}
	return line
}

func assistStep(value any) string {
	if name := publicText(value); name != "" {
		return name
	}
	return "root"
}

func renderUnarmedSteps(out io.Writer, value map[string]any) error {
	steps, _ := value["unarmed_steps"].([]any)
	if len(steps) == 0 {
		return nil
	}
	rows := [][]string{{"STEP", "ASSIST"}}
	for _, value := range steps {
		step := value.(map[string]any)
		name := publicText(step["step"])
		if name == "" {
			name = publicText(step["name"])
		}
		rows = append(rows, []string{name, publicText(step["reason"])})
	}
	return renderTable(out, rows)
}

func assistCycleLine(c map[string]any) string {
	line := fmt.Sprint(c["sequence"]) + " · " + assistStep(c["step"]) + " · " + publicText(c["actor"]) + " · " + publicText(c["outcome"])
	if cause := publicText(c["cause"]); stepmodel.HoldLossReason(cause) {
		line += " · " + cause
	}
	return line
}

func stepAssistText(step map[string]any) string {
	outcome := publicText(step["assist_state"])
	if outcome == string(stepmodel.StepFailed) {
		if detail := publicText(step["assist_detail"]); detail != "" {
			return detail
		}
	}
	return outcome
}
