package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestProductionHoldGitExec(t *testing.T) {
	for _, tc := range []struct {
		name, argv, output string
		refused            bool
	}{
		{"commit", `["git","commit","-am","repair"]`, "", true},
		{"update-ref", `["git","update-ref","refs/heads/repair","HEAD"]`, "", true},
		{"hash-object", `["git","hash-object","-w","file.txt"]`, "", true},
		{"git-ref-helper", `["git-update-ref","refs/heads/repair","HEAD"]`, "", true},
		{"env-hash", `["env","GIT_OPTIONAL_LOCKS=0","git","hash-object","-w","file.txt"]`, "", true},
		{"log-output", `["git","log","--output=report.txt"]`, "", true},
		{"diff", `["git","diff","--","file.txt"]`, "+reviewed repair", false},
		{"attr-status", `["git","--attr-source=HEAD","status","--short"]`, "file.txt", false},
		{"attr-diff", `["git","--attr-source=HEAD","diff"]`, "+reviewed repair", false},
		{"attr-log", `["git","--attr-source=HEAD","log","-1","--format=%s"]`, "initial", false},
		{"attr-show", `["git","--attr-source=HEAD","show","--stat"]`, "file.txt", false},
		{"hash-read", `["git","hash-object","file.txt"]`, "86e38632db46407b8ff54358d2fb44c114527871", false},
		{"branch-query", `["git","branch","--show-current"]`, "main", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkProductionHoldGitExec(t, tc.argv, tc.output, tc.refused)
		})
	}
}

func checkProductionHoldGitExec(t *testing.T, argv, output string, refused bool) {
	t.Helper()
	f, helper := productionHoldChain(t, false, "inline")
	installHoldGitRepository(t, helper)
	h := f.listAndWait(t, 1)
	before := f.readPatch(t, h.Step)
	if !strings.Contains(before, "+fix 1") {
		t.Fatal("fixture has no repair to preserve", before)
	}
	wantCode, wantExecs := 0, 1
	if refused {
		wantCode, wantExecs = 1, 0
	}
	raw := f.run(t, wantCode, "run", "hold", "exec", "--id", f.status.run.ID, "--step", h.Step, "--argv", argv, "--json")
	if refused {
		var problem struct{ Reason, Remedy string }
		if err := json.Unmarshal(raw, &problem); err != nil || problem.Reason != "Git writes are disabled in holds" || problem.Remedy != "Edit files here and commit outside the hold." {
			t.Fatal("Git write lost its refusal or remedy", string(raw), err)
		}
	} else {
		var result apicontract.ExecResult
		if err := json.Unmarshal(raw, &result); err != nil || result.ExitCode != 0 || !strings.Contains(result.Stdout, output) {
			t.Fatal("Git read lost its exec result", string(raw), err)
		}
	}
	if helper.execs != wantExecs || f.readPatch(t, h.Step) != before {
		t.Fatal("unexpected dispatch or changed repair patch", helper.execs)
	}
}

func TestProductionHoldPatchReadRecordsGitRefusal(t *testing.T) {
	f, helper := productionHoldChain(t, false, "inline")
	repo := installHoldGitRepository(t, helper)
	h := f.listAndWait(t, 1)
	f.run(t, 0, "run", "hold", "exec", "--id", f.status.run.ID, "--step", h.Step, "--argv", `["true"]`)
	repo.Git(t, repo.Work, "hash-object", "-w", "file.txt")
	record := f.run(t, 1, "run", "patch", f.status.run.ID, "--json")
	if !strings.Contains(string(record), assistpatch.GitMetadataReason) {
		t.Fatal("patch preview did not refuse the Git change", string(record))
	}
	var run apicontract.RunRecord
	raw := f.run(t, 0, "run", "get", f.status.run.ID, "--detail", "--json")
	if err := json.Unmarshal(raw, &run); err != nil || len(run.AssistCycles) != 1 {
		t.Fatal("missing inspection cycle", string(raw), err)
	}
	cycle := run.AssistCycles[0]
	if cycle.Generation != h.Generation || cycle.ExecCount != 1 || cycle.RefusalCount != 1 || len(cycle.Refusals) != 1 || cycle.Refusals[0].Reason != assistpatch.GitMetadataReason {
		t.Fatal("patch refusal missing from inspection cycle", cycle)
	}
}

func installHoldGitRepository(t *testing.T, helper *productionHelper) *gittest.Fixture {
	t.Helper()
	repo := gittest.New(t)
	before, err := assistpatch.SnapshotRoot(t.Context(), repo.Work)
	if err != nil {
		t.Fatal(err)
	}
	repo.Write(t, "file.txt", []byte("reviewed repair\n"))
	helper.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		switch q.Command[1] {
		case "exec":
			argv := q.Command[slices.Index(q.Command, "--")+1:]
			if argv[0] == "git" {
				if _, err := io.WriteString(q.Out, repo.Git(t, repo.Work, argv[1:]...)); err != nil {
					return err
				}
			}
		case "preview":
			_, err := assistpatch.CollectSource(ctx, repo.Work, before, assistpatch.SourcePolicy{})
			if err != nil {
				_, err = fmt.Fprintf(q.Err, "oberth-hold: {\"t\":\"refused\",\"generation\":1,\"operation_id\":\"patch-preview\",\"reason\":%q}\n", publicerr.Classify(err).Reason())
				return err
			}
		}
		return helper.exec(ctx, q)
	}
	return repo
}
