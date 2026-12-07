package main

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
)

func TestEvidenceHelpUsesRegistryDescriptions(t *testing.T) {
	app, out, _ := fixture(t, fake.Bindings())
	for _, row := range commands() {
		if row.definition.Name != "promote" && row.definition.Name != "run_hold_exec" && row.definition.Name != "run_resume" {
			continue
		}
		for _, words := range [][]string{strings.Fields(row.path), {"tool", row.definition.Name}} {
			out.Reset()
			if app.run(t.Context(), append([]string{"help"}, words...)) != 0 {
				t.Fatal("help failed", words)
			}
			description := cliWords(row.definition.Description)
			if !strings.Contains(strings.Join(strings.Fields(out.String()), " "), description) {
				t.Fatal("help omitted registry evidence rules", words, out.String())
			}
		}
	}
}

func TestOtherCommandHelpKeepsSummaryAndArguments(t *testing.T) {
	app, out, _ := fixture(t, fake.Bindings())
	for _, row := range commands() {
		if row.definition.Name == "promote" || row.definition.Name == "run_hold_exec" || row.definition.Name == "run_resume" {
			continue
		}
		// A unique description proves unrelated tools do not gain extra prose.
		row.definition.Description = "Unexpected extra command description."
		out.Reset()
		if app.commandHelp(row) != 0 || strings.Contains(strings.Join(strings.Fields(out.String()), " "), row.definition.Description) {
			t.Fatal("unrelated help changed", row.definition.Name)
		}
	}
}

func TestOtherHelpKeepsItsOwnScope(t *testing.T) {
	app, out, _ := fixture(t, fake.Bindings())
	row, _, _ := findCommand(commands(), []string{"promote"})
	description := cliWords(row.definition.Description)
	for name := range commandCatalogue() {
		if name == "promote" {
			continue
		}
		out.Reset()
		if app.run(t.Context(), append([]string{"help"}, strings.Fields(name)...)) != 0 {
			t.Fatal("help failed", name)
		}
		if strings.Contains(strings.Join(strings.Fields(out.String()), " "), description) {
			t.Fatal("promotion rules leaked into unrelated help", name)
		}
	}
}
