package apicontract

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// CommandForm renders advice with the CLI's declarations. The server sends
// the call and its workflow context; it does not generate a shell command.
func CommandForm(next *stepmodel.NextStep, definitions []Definition) string {
	if next == nil {
		return ""
	}
	if command, ok := preparationCommand(next); ok {
		return boundedCommand(command, boundedToolCommand(next, definitions))
	}
	command := boundedToolCommand(next, definitions)
	if command == "oberth run list" || omittedLogStep(next, command) {
		return command
	}
	if next.Name == "issue_get" && next.Message != "" {
		return next.Message
	}
	note := next.Message
	if next.Name == "run_patch" && note == "Commit the patch, then push for a full run." {
		note = "commit; push -o oberth.run=1"
	}
	if note != "" {
		separator := " # "
		if next.Name == "run_patch" && strings.HasPrefix(note, "commit;") {
			separator = " #"
		}
		command = boundedCommand(command+separator+note, command)
	}
	return command
}

// FirstCommandForm retains the held pickup's exact selector without imposing
// the separate run-next line budget.
func FirstCommandForm(next *stepmodel.NextStep, definitions []Definition) string {
	if next == nil {
		return ""
	}
	return toolCommand(next, definitions)
}

func boundedToolCommand(next *stepmodel.NextStep, definitions []Definition) string {
	fallback := "oberth log " + publicerr.ShellWord(fmt.Sprint(next.Arguments["id"]))
	return boundedCommand(toolCommand(next, definitions), boundedCommand(fallback, "oberth run list"))
}

func preparationCommand(next *stepmodel.NextStep) (string, bool) {
	switch next.Before {
	case "push_full_run":
		return "git push oberth HEAD -o oberth.run=1", true
	case "fix_commit_push":
		return "git push oberth HEAD -o oberth.run=1 # fix and commit first", true
	case "review_commit_push":
		return "git push oberth HEAD -o oberth.run=1 # review patch and commit first", true
	case "push_resume":
		return "git push oberth HEAD -o oberth.resume=1", true
	case "push_fix":
		id, _ := next.Arguments["id"].(string)
		command := "git push oberth HEAD # run_resume " + publicerr.ShellWord(id)
		if _, estimate, ok := strings.Cut(next.Message, " ~"); ok {
			command = boundedCommand(command+"; ~"+estimate, command)
		}
		return command, true
	case "ask_operator", stepmodel.BeforeResumeFinishing:
		return next.Message, true
	}
	return "", false
}

func toolCommand(next *stepmodel.NextStep, definitions []Definition) string {
	for _, definition := range definitions {
		if definition.Name != next.Name {
			continue
		}
		path := definition.Command
		if path == "-" {
			path = "tool " + definition.Name
		}
		command := "oberth " + path
		fields := Arguments(definition.InputType)
		slices.SortStableFunc(fields, positionalFirst)
		for _, field := range fields {
			if next.Name == "run_logs" && field.Name == "step" || next.Name == "promote" && field.Name == "repo" {
				continue
			}
			if value, present := next.Arguments[field.Name]; present {
				command += commandArgument(next.Name, field, value)
			}
		}
		if next.Name == "run_logs" {
			command = logStepCommand(command, next)
		}
		return command
	}
	return ""
}

func positionalFirst(a, b Argument) int {
	if a.Position > 0 && b.Position == 0 {
		return -1
	}
	if a.Position == 0 && b.Position > 0 {
		return 1
	}
	return a.Position - b.Position
}

func commandArgument(name string, field Argument, value any) string {
	if name == "run_get" && field.Name == "view" && value == "full" {
		return " --detail"
	}
	typ := field.Field.Type
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	word := fmt.Sprint(value)
	if typ.Kind() != reflect.String {
		encoded, _ := json.Marshal(value)
		word = string(encoded)
	}
	if field.Position > 0 {
		return " " + publicerr.ShellWord(word)
	}
	return " --" + strings.ReplaceAll(field.Name, "_", "-") + " " + publicerr.ShellWord(word)
}

func logStepCommand(command string, next *stepmodel.NextStep) string {
	step, ok := next.Arguments["step"].(string)
	if !ok || strings.ContainsAny(step, "\r\n\x00") || strings.HasPrefix(step, "-") {
		return command
	}
	return command + " " + publicerr.ShellWord(step)
}

func boundedCommand(command, fallback string) string {
	if utf8.RuneCountInString(command) <= 80 {
		return command
	}
	return fallback
}

func omittedLogStep(next *stepmodel.NextStep, command string) bool {
	if next.Name != "run_logs" {
		return false
	}
	step, ok := next.Arguments["step"].(string)
	return ok && step != "" && !strings.HasSuffix(command, " "+publicerr.ShellWord(step))
}
