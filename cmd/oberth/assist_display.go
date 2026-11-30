package main

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

func assistSummary(run map[string]any) string {
	number, _ := run["assist_count"].(json.Number)
	count, err := number.Int64()
	if err != nil || count <= 0 {
		return ""
	}
	parts := []string{fmt.Sprintf("assisted ×%d", count)}
	if steps, ok := run["assist_steps"].([]any); ok {
		names := []string{}
		for _, v := range steps {
			names = append(names, assistStep(v))
		}
		if len(names) > 0 {
			parts = append(parts, strings.Join(names, ", "))
		}
	}
	actors := []string{}
	seen := map[string]bool{}
	if cycles, ok := run["assist_cycles"].([]any); ok {
		for _, value := range cycles {
			c, ok := value.(map[string]any)
			if !ok {
				continue
			}
			a := publicText(c["actor"])
			if a != "" && !seen[a] {
				seen[a] = true
				actors = append(actors, a)
			}
		}
	}
	if len(actors) > 0 {
		parts = append(parts, strings.Join(actors, ", "))
	}
	return strings.Join(parts, " · ")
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
	_, err := io.WriteString(out, publicText(value["patch"]))
	return err
}

func renderAssistFacts(out io.Writer, run map[string]any, detail bool) error {
	if text := assistSummary(run); text != "" {
		if err := writeWrapped(out, text); err != nil {
			return err
		}
	}
	if detail {
		if rows, ok := run["assist_cycles"].([]any); ok {
			for _, row := range rows {
				c := row.(map[string]any)
				if err := writeWrapped(out, fmt.Sprint(c["sequence"])+" · "+assistStep(c["step"])+" · "+publicText(c["actor"])+" · "+publicText(c["outcome"])); err != nil {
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

func assistStep(value any) string {
	if name := publicText(value); name != "" {
		return name
	}
	return "root"
}
