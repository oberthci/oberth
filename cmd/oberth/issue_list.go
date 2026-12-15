package main

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"strconv"
	"strings"
)

// renderIssues leads with the list's counts on one line, then a notice when
// delivery was not observed, the workspace's milestones one to a line, the
// page's place in the filtered total, its issues and the commands that continue.
func renderIssues(out io.Writer, page map[string]any, detail bool) error {
	counts, _ := page["counts"].(map[string]any)
	summary := issueCountSummary(counts)
	if _, err := fmt.Fprintln(out, summary); err != nil {
		return err
	}
	// A row is one line however long its title is.
	for _, row := range issueRows(page) {
		if _, err := fmt.Fprintln(out, row); err != nil {
			return err
		}
	}
	if err := renderIssueListFacts(out, page, detail); err != nil {
		return err
	}

	issues, _ := page["issues"].([]any)
	if len(issues) > 0 {
		offset, _ := strconv.Atoi(pageNumber(page["offset"]))
		position := "Showing " + strconv.Itoa(offset+1) + "-" + strconv.Itoa(offset+len(issues)) + " of " + pageNumber(page["total"]) + "."
		if err := writeWrapped(out, position); err != nil {
			return err
		}
	}
	if detail {
		if err := renderFacts(out, "issues", issues, true); err != nil {
			return err
		}
	} else if err := renderIssueTable(out, issues); err != nil {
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
			label := "milestone #" + pageNumber(m["id"]) + " " + strings.Join(strings.Fields(issueListTitle(m)), " ")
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
	for _, key := range []string{"merged", "released"} {
		if n, ok := counts[key]; ok && n == nil {
			return row + "delivery unknown"
		} else if !ok {
			counts[key] = json.Number("0")
		}
	}
	return row + pageNumber(counts["merged"]) + " merged, " + pageNumber(counts["released"]) + " released"
}

func pageNumber(value any) string {
	number, _ := value.(json.Number)
	return number.String()
}

func renderIssueTable(out io.Writer, issues []any) error {
	if len(issues) == 0 {
		return writeWrapped(out, "no issues")
	}
	rows := [][]string{{"ID", "VIEW", "AGENT", "UPDATED", "TITLE"}}
	for _, value := range issues {
		issue, ok := value.(map[string]any)
		if !ok {
			return fmt.Errorf("invalid issue row")
		}
		view := publicText(issue["view"])

		row := []string{pageNumber(issue["id"]), view, issueHolder(issue), publicText(issue["updated_at"]), issueListTitle(issue)}
		for i := range row {
			row[i] = strings.Join(strings.Fields(safeDisplay(row[i])), " ")
		}
		rows = append(rows, row)
	}
	return renderTable(out, rows)
}

func issueHolder(issue map[string]any) string {
	lock, current := issue["lock"].(map[string]any)
	if !current {
		lock, _ = issue["last_worker"].(map[string]any)
	}
	if lock == nil {
		return "-"
	}
	holder := publicText(lock["agent"])
	if holder == "" {
		holder = publicText(lock["owner"])
	}
	if host := publicText(lock["host"]); host != "" {
		holder += "@" + host
	}
	if !current || lock["ended_at"] != nil {
		holder = "was " + holder
	}
	return holder
}

func renderIssueListFacts(out io.Writer, page map[string]any, detail bool) error {
	for _, key := range []string{"agents", "finished"} {
		if values, ok := page[key].(map[string]any); ok {
			if key == "agents" {
				values = maps.Clone(values)
				delete(values, "rows")
			}
			if err := renderFacts(out, key, values, detail); err != nil {
				return err
			}
		}
	}
	return nil
}

func issueCountSummary(counts map[string]any) string {
	count := func(key string) string { return pageNumber(counts[key]) + " " + key }
	summary := count("open") + " ("
	for i, key := range []string{"working", "review", "blocked", "idle", "merged", "backlog"} {
		if i > 0 {
			summary += ", "
		}
		n, present := counts[key]
		if present && n == nil {
			summary += key + " unknown"
			continue
		}
		if !present {
			n = json.Number("0")
		}
		summary += pageNumber(n) + " " + key
	}
	summary += "), " + count("closed")
	for _, key := range []string{"high", "medium", "low"} {
		n := pageNumber(counts[key])
		if n == "" {
			n = "0"
		}
		summary += "; " + n + " " + key
	}
	return summary
}

func issueListTitle(issue map[string]any) string {
	if title := publicText(issue["short_title"]); title != "" {
		return title
	}
	return publicText(issue["title"])
}
