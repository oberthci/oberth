package main

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/oberthci/oberth/internal/stepmodel"
)

// Old printed offers remain fixtures for command-output parity.
func nextFixture(text string) *stepmodel.NextStep {
	if text == "" {
		return nil
	}
	command, note := text, ""
	if at := nextCommentStart(text); at >= 0 {
		command, note = text[:at], strings.TrimSpace(text[at+2:])
	}
	if strings.HasPrefix(command, "git push") {
		return pushNextFixture(command, note)
	}
	return commandNextFixture(command, note)
}

func pushNextFixture(command, note string) *stepmodel.NextStep {
	next := stepmodel.NextCall("run_logs", map[string]any{"id": "12345678"})
	switch {
	case strings.HasPrefix(note, "run_resume "):
		id, estimate, _ := strings.Cut(strings.TrimPrefix(note, "run_resume "), "; ~")
		next.Arguments["id"] = id
		next.Before, next.Message = "push_fix", "Fix and commit; push the fix, then call run_resume with its commit."
		if estimate != "" {
			next.Message += " ~" + estimate
		}
	case strings.Contains(command, "oberth.resume=1"):
		next.Before = "push_resume"
	case note == "fix and commit first":
		next.Before = "fix_commit_push"
	case note == "review patch and commit first":
		next.Before = "review_commit_push"
	default:
		next.Before = "push_full_run"
	}
	return next
}

func commandNextFixture(command, note string) *stepmodel.NextStep {
	if name, args, ok := strings.Cut(command, " "); ok && !strings.HasPrefix(command, "oberth ") {
		next := stepmodel.NextCall(name, map[string]any{})
		_ = json.Unmarshal([]byte(args), &next.Arguments)
		return next
	}
	words, ok := shellWords(command)
	if !ok || len(words) == 0 {
		panic(command)
	}

	row, rest, ok := fixtureCommand(words[1:])
	if !ok {
		panic(command)
	}
	next := stepmodel.NextCall(row.definition.Name, map[string]any{})
	if row.definition.Name == "run_logs" && len(rest) > 1 && !strings.HasPrefix(rest[1], "--") {
		next.Arguments["step"] = rest[1]
		rest = append(rest[:1], rest[2:]...)
	}
	nextFixtureArguments(next, rest)

	if next.Name == "promote" {
		next.Arguments["repo"] = "origin/team/widget"
	}
	if note == "commit; push -o oberth.run=1" {
		note = "Commit the patch, then push for a full run."
	}
	next.Message = note
	return next
}

func nextFixtureArguments(next *stepmodel.NextStep, rest []string) {
	for i := 0; i < len(rest); i++ {
		word := rest[i]
		if word == "--detail" {
			next.Arguments["view"] = "full"
			continue
		}
		if strings.HasPrefix(word, "--") && i+1 < len(rest) {
			next.Arguments[strings.ReplaceAll(word[2:], "-", "_")] = rest[i+1]
			i++
			continue
		}
		key := "id"
		if next.Name == "promote" {
			key = "sha"
		}
		next.Arguments[key] = word
	}
}

func fixtureCommand(words []string) (command, []string, bool) {
	for _, row := range slices.Backward(commands()) {
		parts := strings.Fields(displayPath(row))
		if len(words) >= len(parts) && slices.Equal(words[:len(parts)], parts) {
			return row, words[len(parts):], true
		}
	}
	return command{}, nil, false
}
