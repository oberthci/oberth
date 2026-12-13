package main

import (
	"bytes"
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/reponame"
	"github.com/oberthci/oberth/internal/stateport"
	"golang.org/x/crypto/ssh"
)

func TestRemedyKeepsLiteralForgeHost(t *testing.T) {
	const host = "run_get"
	const address = "ssh://run_get/team"
	endpoint, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	if err := reponame.ValidateForgeURL(endpoint); err != nil {
		t.Fatal(err)
	}
	_, public := replacementUpstreamKey(t)
	problem := publicerr.Classify(forgeKeyRefusal("origin/team/widget", address, string(ssh.MarshalAuthorizedKey(public))))
	const want = "Add this public key on run_get, then retry."
	if problem.Remedy() != want {
		t.Fatal("unexpected producer remedy", problem.Remedy())
	}
	for _, surface := range []string{"local refusal", "wire refusal", "upstream result"} {
		t.Run(surface, func(t *testing.T) {
			text := renderLiteralForgeRemedy(t, surface, address, problem)
			if !strings.Contains(text, want) {
				t.Errorf("literal forge hostname %q changed in remedy: %s", host, text)
			}
		})
	}
}

func renderLiteralForgeRemedy(t *testing.T, surface, address string, problem *publicerr.Error) string {
	t.Helper()
	app, out, diagnostic := fixture(t, fake.Bindings())
	switch surface {
	case "local refusal":
		if code := app.failed(problem); code != 1 {
			t.Fatal(code)
		}
	case "wire refusal":
		raw, err := json.Marshal(problem)
		if err != nil {
			t.Fatal(err)
		}
		if err := app.render(raw, true, commonOptions{}); err != nil {
			t.Fatal(err)
		}
	case "upstream result":
		raw, err := json.Marshal(apicontract.Upstream{Name: "origin", BaseURL: address, Org: "team", Remedy: problem.Remedy(), Context: problem.Context})
		if err != nil {
			t.Fatal(err)
		}
		if err := app.render(raw, false, commonOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	return out.String() + diagnostic.String()
}

func TestPendingReleaseRemedyStatesRequiredArguments(t *testing.T) {
	app, _, diagnostic := fixture(t, fake.Bindings())
	if code := app.failed(stateport.CheckHoldRelease("pending")); code != 1 {
		t.Fatal(code)
	}
	text := diagnostic.String()
	row, tail, found := findCommand(commands(), []string{"run", "hold", "release"})
	if !found || len(tail) != 0 {
		t.Fatal("release mapping missing")
	}
	_, problems := toolArgs(t.Context(), row, []string{"11111111", "--step", "build"}, strings.NewReader(""), nil)
	t.Logf("release with known run and step, but no category: %v", problems)
	if !strings.Contains(text, "--category") {
		t.Errorf("pending-release guidance omits the required category argument: %s", text)
	}
	pendingReleaseRetry(t, text, "11111111", "build")
}

func pendingReleaseRetry(t *testing.T, text, runID, step string) []string {
	t.Helper()
	_, text, ok := strings.Cut(text, "Retry oberth ")
	if !ok {
		t.Fatal("missing runnable pending-release remedy", text)
	}
	line, _, _ := strings.Cut(text, "\n")
	if err := publicerr.CheckMessage("Retry oberth "+line, 120); err != nil {
		t.Fatal("unbounded retry remedy", line, err)
	}
	line = strings.NewReplacer("<id>", shellArgument(runID), "<step>", shellArgument(step), "<category>", "other").Replace(strings.TrimSuffix(line, "."))
	words, ok := shellWords(line)
	if !ok {
		t.Fatal("retry remedy is not a shell command", line)
	}
	// The user must also supply a reason when choosing other.
	words = append(words, "--reason", "source change")
	row, tail, ok := findCommand(commands(), words)
	if !ok || row.definition.Name != "run_hold_abandon" {
		t.Fatal("retry remedy lost command metadata", words)
	}
	raw, problems := toolArgs(t.Context(), row, tail, strings.NewReader(""), nil)
	var args apicontract.RunHoldAbandonArgs
	if err := json.Unmarshal(raw, &args); err != nil || len(problems) != 0 || args.ID != runID || args.Step != step || args.Category != "other" || args.Reason != "source change" {
		t.Fatal("retry remedy selects the wrong action", string(raw), problems, err)
	}
	return words
}

func TestPendingReleaseRemedyArgumentBounds(t *testing.T) {
	t.Parallel()
	for _, step := range []string{"", "build", "-build's result", strings.Repeat("long", 40), "build\nother", "build\x1b[2J"} {
		t.Run(step, func(t *testing.T) {
			const runID = "11111111-1111-1111-1111-111111111111"
			problem := publicerr.Classify(stateport.CheckHoldRelease("pending"))
			raw, err := json.Marshal(map[string]string{"run_id": runID, "step": step, "remedy": problem.Remedy()})
			if err != nil {
				t.Fatal(err)
			}
			app, out, _ := fixture(t, fake.Bindings())
			if err := app.render(raw, false, commonOptions{}); err != nil {
				t.Fatal(err)
			}
			text := out.String()
			if strings.Contains(text, "<id>") {
				t.Fatal("remedy omitted a known run ID", text)
			}
			if step != "" && step != "build" && step != "-build's result" && !strings.Contains(text, "--step=<step>") {
				t.Fatal("unprintable or overlong selector needs a placeholder", text)
			}
			pendingReleaseRetry(t, text, runID, step)
		})
	}
}

func TestPendingReleaseRefusalUsesSubmittedArguments(t *testing.T) {
	t.Parallel()
	problem := publicerr.Classify(stateport.CheckHoldRelease("pending"))
	raw, err := json.Marshal(problem)
	if err != nil {
		t.Fatal(err)
	}
	options := commonOptions{input: json.RawMessage(`{"id":"11111111","step":"-build's result","category":"other"}`)}
	app, out, diagnostic := fixture(t, fake.Bindings())
	if err := app.render(raw, true, options); err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(diagnostic.String(), "<>") {
		t.Fatal("refusal omitted submitted arguments", diagnostic)
	}
	pendingReleaseRetry(t, diagnostic.String(), "11111111", "-build's result")
	diagnostic.Reset()
	options.json = true
	if err := app.render(raw, true, options); err != nil || !bytes.Equal(out.Bytes(), append(raw, '\n')) || diagnostic.Len() != 0 {
		t.Fatal("submitted arguments changed wire refusal", out, diagnostic, err)
	}
}

func TestCLIRemediesKeepOtherToolLiterals(t *testing.T) {
	t.Parallel()
	for _, remedy := range []string{
		"Inspect run_hold_abandon on run_get, then retry.",
		"Retry run_hold_abandon for this step to finish releasing the hold. Stored evidence.",
	} {
		for _, refused := range []bool{false, true} {
			raw, err := json.Marshal(map[string]string{"reason": "Literal command data", "remedy": remedy})
			if err != nil {
				t.Fatal(err)
			}
			app, out, diagnostic := fixture(t, fake.Bindings())
			if err := app.render(raw, refused, commonOptions{}); err != nil {
				t.Fatal(err)
			}
			text := strings.Join(strings.Fields(out.String()+diagnostic.String()), " ")
			if !strings.Contains(text, remedy) {
				t.Fatal("unrelated remedy changed", refused, remedy, text)
			}
		}
	}
}
