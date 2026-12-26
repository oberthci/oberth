package main

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"strconv"
	"strings"
)

// renderIssues leads with the list counts, the workspace milestones, the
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

// issueRows are the workspace progress rows.
func issueRows(page map[string]any) []string {
	milestones, _ := page["milestones"].([]any)
	rows := make([]string, 0, len(milestones))
	for _, row := range milestones {
		m, _ := row.(map[string]any)
		title := strings.Join(strings.Fields(issueListTitle(m)), " ")
		rows = append(rows, "milestone #"+pageNumber(m["id"])+" "+title+" "+pageNumber(m["done"])+"/"+pageNumber(m["total"])+" done")
	}
	if n := pageNumber(page["unassigned_count"]); n != "" {
		rows = append(rows, n+" unassigned")
	}
	return rows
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
	worker := issue
	if publicText(worker["agent"]) == "" {
		worker = lock
	}
	if worker == nil {
		return "-"
	}
	holder := publicText(worker["agent"])
	if holder == "" {
		holder = publicText(worker["owner"])
	}
	if host := publicText(worker["host"]); host != "" {
		holder += "@" + host
	}
	if lock != nil && (!current || lock["ended_at"] != nil) && publicText(issue["view"]) != "in-progress" {
		holder = "was " + holder
	}
	return holder
}

func renderIssueListFacts(out io.Writer, page map[string]any, detail bool) error {
	if values, ok := page["agents"].(map[string]any); ok {
		values = maps.Clone(values)
		delete(values, "rows")
		return renderFacts(out, "agents", values, detail)
	}
	return nil
}

func issueCountSummary(counts map[string]any) string {
	views, _ := counts["views"].(map[string]any)
	priorities, _ := counts["priorities"].(map[string]any)
	count := func(values map[string]any, key string) string {
		n := pageNumber(values[key])
		if n == "" {
			return "0"
		}
		return n
	}
	return count(views, "open") + " open (" + count(views, "in-progress") + " in-progress, " +
		count(views, "idle") + " idle, " + count(views, "todo") + " not started), " +
		count(views, "backlog") + " backlog, " + count(views, "closed") + " closed, " +
		count(priorities, "high") + " high, " + count(priorities, "medium") + " medium, " + count(priorities, "low") + " low"
}

func issueListTitle(issue map[string]any) string {
	if title := publicText(issue["short_title"]); title != "" {
		return title
	}
	return publicText(issue["title"])
}
