package argoworkflow

import (
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

func documentationPages(t *testing.T) []string {
	t.Helper()
	pages, err := filepath.Glob("../../docs/*.md")
	if err != nil || len(pages) < 6 {
		t.Fatalf("documentation pages missing: %v", err)
	}
	return append([]string{"../../README.md"}, pages...)
}

func documentationReferences(t *testing.T) []string {
	t.Helper()
	pages := documentationPages(t)
	pages = append(pages, "../../AGENTS.md")
	for _, root := range []string{"../../docs/dev", "../../docs/examples", "../../internal/api/skills", "../../agent/skills"} {
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !entry.IsDir() && filepath.Ext(path) == ".md" {
				pages = append(pages, path)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return pages
}

func TestDocumentationReferenceCorpus(t *testing.T) {
	pages := documentationReferences(t)
	for _, file := range []string{
		"../../AGENTS.md",
		"../../docs/dev/FIX.md",
		"../../docs/dev/REVIEW.md",
		"../../internal/api/skills/oberth-ci/SKILL.md",
		"../../internal/api/skills/oberth-ci/references/patch.md",
		"../../agent/skills/oberth/references/cli.md",
	} {
		if !slices.Contains(pages, file) {
			t.Errorf("documentation corpus omitted %s", file)
		}
	}
}

func TestDocumentationRelativeLinks(t *testing.T) {
	t.Parallel()
	for _, file := range documentationReferences(t) {
		body, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, destination := range documentationLinks(string(body)) {
			if err := documentationLink(file, destination); err != nil {
				t.Errorf("%s: %s: %v", file, destination, err)
			}
		}
	}
}

// Cover inline links, reference definitions, and HTML link/image attributes.
func documentationLinks(body string) []string {
	patterns := []string{
		`\[[^\]]*\]\(\s*(<[^>]*>|[^\s)]*)[^)\n]*\)`,
		`(?m)^ {0,3}\[[^\]\n]+\]:\s*(<[^>]*>|\S+)`,
		`(?i)(?:href|src)\s*=\s*["']([^"']*)["']`,
	}
	var links []string
	for _, pattern := range patterns {
		for _, match := range regexp.MustCompile(pattern).FindAllStringSubmatch(body, -1) {
			links = append(links, strings.Trim(match[1], "<>"))
		}
	}
	return links
}

func documentationLink(file, destination string) error {
	u, err := url.Parse(destination)
	if err != nil {
		return err
	}
	if u.IsAbs() || u.Host != "" {
		return nil
	}
	target := file
	if u.Path != "" {
		target = filepath.Join(filepath.Dir(file), filepath.FromSlash(u.Path))
	}
	info, err := os.Stat(target)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return fmt.Errorf("link must name a file")
	}
	if u.Fragment == "" {
		return nil
	}
	body, err := os.ReadFile(target)
	if err != nil {
		return err
	}
	if !documentationAnchors(string(body))[u.Fragment] {
		return fmt.Errorf("missing anchor %q", u.Fragment)
	}
	return nil
}

func documentationAnchors(body string) map[string]bool {
	anchors := map[string]bool{}
	fenced := false
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			fenced = !fenced
		}
		if fenced || !strings.HasPrefix(line, "#") {
			continue
		}
		heading := strings.TrimSpace(strings.Trim(line, "#"))
		slug := strings.Map(func(r rune) rune {
			switch {
			case r == ' ':
				return '-'
			case unicode.IsLetter(r), unicode.IsNumber(r), r == '-', r == '_':
				return unicode.ToLower(r)
			default:
				return -1
			}
		}, heading)
		anchors[slug] = true
	}
	return anchors
}

func TestDocumentationLinksRefuseMissingTargets(t *testing.T) {
	t.Parallel()
	file := "../../README.md"
	for _, destination := range []string{"docs/absent.md", "#absent", "docs/install.md#absent"} {
		if err := documentationLink(file, destination); err == nil {
			t.Errorf("accepted missing target %s", destination)
		}
	}
	links := documentationLinks(`[page](docs/install.md) ![image](picture.png)
[guide]: docs/agents.md
<a href="docs/security.md">security</a>`)
	if len(links) != 4 {
		t.Fatalf("not every supported link found: %v", links)
	}
}

func TestDocumentationSourceBudgets(t *testing.T) {
	t.Parallel()
	pages := documentationPages(t)
	examples, err := filepath.Glob("../../docs/examples/*.yaml")
	if err != nil {
		t.Fatal(err)
	}
	lines := 0
	for _, file := range append(pages, examples...) {
		body, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		count, err := documentationLines(string(body))
		if err != nil {
			t.Errorf("%s: %v", file, err)
		}
		if file == "../../docs/agents.md" {
			inventory, inventoryErr := documentationIdentityTableLines(string(body))
			if inventoryErr != nil {
				t.Error(inventoryErr)
			}
			count -= inventory
		}
		lines += count
	}
	if lines > 1310 {
		t.Errorf("documentation has %d lines; stop above 1310", lines)
	}
}

func documentationLines(body string) (int, error) {
	rows := strings.Split(strings.TrimSuffix(body, "\n"), "\n")
	for number, line := range rows {
		if utf8.RuneCountInString(line) > 100 {
			return len(rows), fmt.Errorf("line %d exceeds 100 characters", number+1)
		}
	}
	return len(rows), nil
}

func TestDocumentationLineLength(t *testing.T) {
	t.Parallel()
	if _, err := documentationLines(strings.Repeat("x", 100)); err != nil {
		t.Fatal("100-character line refused", err)
	}
	if _, err := documentationLines(strings.Repeat("x", 101)); err == nil {
		t.Fatal("101-character line accepted")
	}
}

// GitHub renders a paragraph directly after a table row as one more row.
func documentationTableText(body string) []int {
	fences := regexp.MustCompile("^ *(`{3,}|~{3,})")
	divider := regexp.MustCompile(`^ *\|(?: *:?-+:? *\|)+ *$`)
	end := regexp.MustCompile(`^ *(?:$|#{1,6} |>|[-*+] |[0-9]+[.)] )`)
	var found []int
	fence, table := "", false
	for number, line := range strings.Split(body, "\n") {
		mark := fences.FindStringSubmatch(line)
		switch {
		case fence != "":
			if mark != nil && strings.HasPrefix(mark[1], fence) {
				fence = ""
			}
		case mark != nil:
			fence, table = mark[1], false
		case divider.MatchString(line):
			table = true
		case end.MatchString(line):
			table = false
		case table && !strings.HasPrefix(strings.TrimSpace(line), "|"):
			found, table = append(found, number+1), false
		}
	}
	return found
}

func TestDocumentationKeepsTextOutOfTables(t *testing.T) {
	t.Parallel()
	const table = "| Name | Use |\n| --- | :-: |\n| one | two |\n"
	for body, want := range map[string][]int{
		table + "Text in the table.\n": {4}, table + "\nText.\n": nil, table + "## Heading\nText.\n": nil, table + "- Item\n": nil,
		"```text\n" + table + "Text.\n```\nText.\n": nil, table + "```sh\ntrue\n```\nText.\n": nil,
	} {
		if got := documentationTableText(body); !slices.Equal(got, want) {
			t.Errorf("table text lines %v, want %v in\n%s", got, want, body)
		}
	}
	for _, file := range documentationPages(t) {
		body, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range documentationTableText(string(body)) {
			t.Errorf("%s:%d: text directly after a table row becomes a row; add a blank line", file, line)
		}
	}
}

func TestDocumentationWrappedLinks(t *testing.T) {
	t.Parallel()
	body := "[text that wraps\nonto another line](docs/absent.md)"
	links := documentationLinks(body)
	if len(links) != 1 || links[0] != "docs/absent.md" {
		t.Fatalf("wrapped relative link not found: %v", links)
	}
	if err := documentationLink("../../README.md", links[0]); err == nil {
		t.Fatal("wrapped link to missing file accepted")
	}
}

// Mandatory authority inventories have exact row budgets; authored prose and
// examples retain their existing shared cap, and every source line stays bounded.
func documentationIdentityTableLines(body string) (int, error) {
	var groups []int
	rows := 0
	for _, line := range append(strings.Split(body, "\n"), "") {
		if strings.HasPrefix(line, "|") {
			rows++
		} else if rows > 0 {
			groups = append(groups, rows)
			rows = 0
		}
	}
	if !slices.Equal(groups, []int{5, 83, 12}) {
		return 0, fmt.Errorf("host and authority tables need 3 hosts, 81 tools and 10 repair actions, with headers: %v", groups)
	}
	return 95, nil
}

func TestDocumentationIdentityTableBudgets(t *testing.T) {
	for _, lengths := range [][]int{nil, {83, 12}, {4, 83, 12}, {6, 83, 12}, {5, 82, 12}, {5, 84, 12}, {5, 83, 13}, {5, 83, 12, 1}, {5, 83, 12}} {
		var body strings.Builder
		for _, count := range lengths {
			body.WriteString(strings.Repeat("| row |\n", count))
			body.WriteString("\n")
		}
		got, err := documentationIdentityTableLines(body.String())
		want := slices.Equal(lengths, []int{5, 83, 12})
		if (err == nil) != want || want && got != 95 {
			t.Fatal(lengths, got, err)
		}
	}
}
