package main

import (
	"flag"
	"slices"
	"strings"

	"github.com/oberthci/oberth/internal/stateport"
)

func (a application) bespokeHelp(words []string) (int, bool) {
	if slices.Equal(words, []string{"tool"}) {
		return a.nativeHelp(nativeHelpRequest{"tool <name> [JSON|-]", commandCatalogue()["tool"].Summary, flag.NewFlagSet("tool", flag.ContinueOnError), true}), true
	}
	if slices.Equal(words, []string{"tool", "list"}) {
		return a.nativeHelp(nativeHelpRequest{"tool list", commandCatalogue()["tool list"].Summary, flag.NewFlagSet("tool list", flag.ContinueOnError), false}), true
	}

	for _, flow := range flowCommands() {
		if helpPrefix(words, flow.name) {
			if row, _, ok := findCommand(commands(), words); ok && len(strings.Fields(row.path)) > len(strings.Fields(flow.name)) {
				continue
			}
			return a.nativeHelp(nativeHelpRequest{flow.usage, flow.summary, flowFlags(flow.name), flow.name != "whoami"}), true
		}
	}
	if row, ok := installationCommandFor(words); ok {
		return a.nativeHelp(nativeHelpRequest{installationSynopsis(row.name), row.summary, installationFlags(row.name), false}), true
	}
	if helpPrefix(words, "restore-database") {
		var destination string
		flags := restoreDatabaseFlags(&destination, &stateport.Options{})
		return a.nativeHelp(nativeHelpRequest{flags.Name() + " [flags]", commandCatalogue()[flags.Name()].Summary, flags, false}), true
	}
	if helpPrefix(words, issueNoteMigration) {
		flags := issueNoteMigrationFlags(&issueNoteMigrationOptions{})
		return a.nativeHelp(nativeHelpRequest{issueNoteMigration + " --database <path> [--dry-run|--apply]", commandCatalogue()[issueNoteMigration].Summary, flags, false}), true
	}
	if helpPrefix(words, "version") {
		name := "version"
		f := flag.NewFlagSet(name, flag.ContinueOnError)
		f.Bool(strings.TrimPrefix(versionFlags()[0], "--"), false, "Print the storage schema version.")
		return a.nativeHelp(nativeHelpRequest{name, commandCatalogue()["version"].Summary, f, false}), true
	}
	if request, ok := stdioHelp(words); ok {
		return a.nativeHelp(request), true
	}
	return 0, false
}

func stdioHelp(words []string) (nativeHelpRequest, bool) {
	for _, name := range []string{"mcp", "channel"} {
		if helpPrefix(words, name) {
			return nativeHelpRequest{name + " [flags]", commandCatalogue()[name].Summary, stdioFlags(name), false}, true
		}
	}
	return nativeHelpRequest{}, false
}

type nativeHelpRequest struct {
	synopsis, summary string
	flags             *flag.FlagSet
	transport         bool
}

func (a application) nativeHelp(h nativeHelpRequest) int {
	lines := []string{"oberth " + h.synopsis, h.summary}
	if h.flags.Name() == "promote" {
		row, _, _ := findCommand(commands(), []string{"promote"})
		lines = append(lines, cliWords(row.definition.Description))
	}
	h.flags.VisitAll(func(f *flag.Flag) {
		kind, usage := flag.UnquoteUsage(f)
		if kind == "" {
			kind = "boolean"
		}
		lines = append(lines, "--"+f.Name+" ("+kind+"): "+usage)
	})
	if h.transport {
		for _, f := range transportFlags(&commonOptions{}) {
			lines = append(lines, "--"+f.name+" ("+f.kind+"): "+f.description)
		}
	}
	if h.transport || h.flags.Name() == "whoami" {
		lines = append(lines, "--detail: show full detail", "--json, -o json: print the JSON result")
	}
	lines = append(lines, "--help, -h: show this help")
	for _, line := range lines {
		if writeWrapped(a.out, line) != nil {
			return 1
		}
	}
	return 0
}
func helpPrefix(words []string, name string) bool {
	parts := strings.Fields(name)
	return len(words) >= len(parts) && slices.Equal(words[:len(parts)], parts)
}
