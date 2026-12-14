package main

import (
	"fmt"
	"io"
	"slices"
	"strings"
)

func renderPublications(out io.Writer, publications []any, page map[string]any) error {
	if len(publications) == 0 {
		return writeWrapped(out, "no publications")
	}
	for _, row := range publications {
		publication, ok := row.(map[string]any)
		if !ok {
			return fmt.Errorf("invalid publication row")
		}
		fields := []string{"Publication " + publicText(publication["id"]), publicText(publication["status"]), publicText(publication["repo"]), publicText(publication["ref"]), publicText(publication["reason"])}
		fields = slices.DeleteFunc(fields, func(value string) bool { return value == "" })
		if _, err := fmt.Fprintln(out, strings.ReplaceAll(safeDisplay(strings.Join(fields, "  ")), "\n", " ")); err != nil {
			return err
		}
	}
	if cursor := publicText(page["next_cursor"]); cursor != "" {
		return writeWrapped(out, "Next page: oberth publication list --before "+cursor)
	}
	return nil
}
