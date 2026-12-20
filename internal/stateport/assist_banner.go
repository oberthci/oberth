package stateport

import (
	"cmp"
	"fmt"
	"strings"
	"unicode"

	"github.com/oberthci/oberth/internal/gitoid"
	"github.com/oberthci/oberth/internal/model"
)

const MaxAssistLogAudits = 65

// AssistNote is deliberately supplied prose, limited to one labelled line.
func AssistNote(value string) string { return assistLine(value, 200) }

func assistLine(value string, limit int) string {
	value = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, value)
	runes := []rune(strings.Join(strings.Fields(value), " "))
	return string(runes[:min(len(runes), limit)])
}

// AssistBanner renders recorded metadata using audit IDs for command references.
func AssistBanner(c model.AssistCycle, audits []HoldAudit, stagedCommit string) string {
	audits = cycleAudits(c, audits)
	omitted := len(audits) > MaxAssistLogAudits
	note, failed := "", "unknown (exit code not recorded)"
	for _, a := range audits {
		if a.Cycle.Operation == "resume" || a.Cycle.Operation == "reserve" {
			if c.Actor == "" {
				c.Actor = a.Actor
			}
			note = a.Note
			if a.FailedExit != nil {
				failed = fmt.Sprint(*a.FailedExit)
			}
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "##### Oberth assist cycle %d (operator %s) #####\n- failed: exit %s\n", c.Sequence, assistLine(c.Actor, 120), failed)
	matched := audits[max(0, len(audits)-MaxAssistLogAudits):]
	count := assistExecLines(&b, matched, omitted)
	if omitted || count > 16 {
		b.WriteString("- exec: additional audit entries omitted\n")
	}
	if commit := cmp.Or(c.FixSHA, stagedCommit); gitoid.Valid(commit) {
		fmt.Fprintf(&b, "- resume commit: %s\n", commit)
	} else if c.Patch.Digest != "" {
		fmt.Fprintf(&b, "- changed: %d files; patch sha256 %s\n", len(c.Patch.Files), c.Patch.Digest)
	}
	if note != "" {
		fmt.Fprintf(&b, "operator note: %s\n", AssistNote(note))
	}
	b.WriteString("resuming step\n")
	return b.String()
}

func cycleAudits(c model.AssistCycle, audits []HoldAudit) []HoldAudit {
	var matched []HoldAudit
	for _, a := range audits {
		if a.Kind != "offer" && a.NodeID == c.NodeID && a.PodUID == c.PodUID && a.Cycle != nil && a.Cycle.Generation == c.Generation && a.Cycle.NativeUID == c.NativeUID {
			matched = append(matched, a)
		}
	}
	return matched
}

type assistExec struct {
	auditID  int64
	digest   string
	execID   string
	argc     int
	outcome  string
	finished bool
}

func assistExecLines(b *strings.Builder, audits []HoldAudit, omitted bool) int {
	var commands []assistExec
	for _, a := range audits {
		switch a.Cycle.Operation {
		case "exec":
			commands = append(commands, assistExec{auditID: a.ID, digest: a.ArgvSHA256, execID: a.Cycle.ExecID, argc: a.Argc, outcome: "exit unknown"})
		case "checkpoint":
			if !omitted || a.Cycle.ExecID != "" {
				finishAssistExec(commands, *a.Cycle, "")
			}
		case "refusal":
			if a.Cycle.ExecID != "" && ValidHoldRefusalReason(a.RefusalReason) {
				finishAssistExec(commands, *a.Cycle, a.RefusalReason)
			}
		}
	}
	for _, command := range commands[:min(16, len(commands))] {
		fmt.Fprintf(b, "- exec: [redacted; argc %d; audit %d] -> %s\n", command.argc, command.auditID, command.outcome)
	}
	return len(commands)
}

func finishAssistExec(commands []assistExec, receipt AssistCycleChange, refusal string) {
	match := -1
	for i := range commands {
		c := &commands[i]
		if c.finished || c.execID != receipt.ExecID || refusal == "" && c.digest != receipt.ExecSHA256 {
			continue
		}
		if match >= 0 {
			return // Legacy overlapping identical commands have no unambiguous receipt.
		}
		match = i
	}
	if match >= 0 {
		commands[match].finished = true
		switch {
		case refusal != "":
			commands[match].outcome = "refused: " + assistLine(refusal, 40)
		case receipt.Exit != nil:
			commands[match].outcome = fmt.Sprintf("exit %d", *receipt.Exit)
		}
	}
}
