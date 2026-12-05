package main

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// renderIssues leads with the list's counts on one line, then a notice when
// delivery was not observed, the workspace's milestones one to a line, the
// page's place in the filtered total, its issues and the commands that continue.
func renderIssues(out io.Writer, page map[string]any, detail bool) error {
	counts, _ := page["counts"].(map[string]any)
	count := func(key string) string { return pageNumber(counts[key]) + " " + key }
	summary := count("open") + " (" + count("todo") + ", " + count("active") + ", " + count("waiting") + ", " +
		count("review") + ", " + count("stale") + "), " + count("closed")
	if err := writeWrapped(out, summary); err != nil {
		return err
	}
	// A row is one line however long its title is.
	for _, row := range issueRows(page) {
		if _, err := fmt.Fprintln(out, row); err != nil {
			return err
		}
	}
	for _, key := range []string{"agents", "finished"} {
		if values, ok := page[key].(map[string]any); ok {
			if err := renderFacts(out, key, values, detail); err != nil {
				return err
			}
		}
	}
	issues, _ := page["issues"].([]any)
	if len(issues) > 0 {
		offset, _ := strconv.Atoi(pageNumber(page["offset"]))
		position := "Showing " + strconv.Itoa(offset+1) + "-" + strconv.Itoa(offset+len(issues)) + " of " + pageNumber(page["total"]) + "."
		if err := writeWrapped(out, position); err != nil {
			return err
		}
	}
	if err := renderFacts(out, "issues", issues, detail); err != nil {
		return err
	}
	return renderIssueCursors(out, page)
}

func renderIssueCursors(out io.Writer, page map[string]any) error {
	if cursor := pageNumber(page["next_before"]); cursor != "" {
		if err := writeWrapped(out, "Older page: oberth issue list --before "+cursor); err != nil {
			return err
		}
	}
	if cursor := pageNumber(page["next_after"]); cursor != "" {
		return writeWrapped(out, "Newer page: oberth issue list --after "+cursor)
	}
	return nil
}

// issueRows are the delivery notice and the workspace's progress rows.
func issueRows(page map[string]any) []string {
	rows := []string{}
	if page["delivery_incomplete"] == true {
		rows = append(rows, "delivery unknown: evidence was not read in time; read again")
	}
	if workspace, ok := page["workspace"].(map[string]any); ok {
		milestones, _ := workspace["milestones"].([]any)
		for _, row := range milestones {
			m, _ := row.(map[string]any)
			label := "milestone #" + pageNumber(m["id"]) + " " + strings.Join(strings.Fields(fmt.Sprint(m["title"])), " ")
			if due, _ := m["due"].(string); due != "" {
				label += " (due " + due + ")"
			}
			rows = append(rows, issueProgress(label, m["counts"]))
		}
		rows = append(rows, issueProgress("unassigned", workspace["unassigned"]))
	}
	return rows
}

// issueProgress is a milestone's or the unassigned issues' counts on one line.
func issueProgress(label string, value any) string {
	counts, ok := value.(map[string]any)
	if !ok {
		return label
	}
	row := label + ": " + pageNumber(counts["open"]) + " open, " + pageNumber(counts["closed"]) + " closed, "
	// A count is null while delivery is unknown and absent at zero.
	for _, key := range []string{"landed", "released"} {
		if n, ok := counts[key]; ok && n == nil {
			return row + "delivery unknown"
		} else if !ok {
			counts[key] = json.Number("0")
		}
	}
	return row + pageNumber(counts["landed"]) + " landed, " + pageNumber(counts["released"]) + " released"
}

func pageNumber(value any) string {
	number, _ := value.(json.Number)
	return number.String()
}
