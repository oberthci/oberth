//go:build linux

package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestCheckScriptAdviceUsesCommittedTree(t *testing.T) {
	f := composeFixture(t, composeBinary(t))
	f.git.Write(t, "scripts/start.sh", []byte("echo test\n"))
	sha := f.prepareCommit(t)
	f.prepareAdministrator(t)
	cancel, done := f.run(t)
	defer cancel()
	f.checkStarting(t, done)
	f.waitStarted(t, done)
	// The local overlay includes the workflow alone. This file is still untracked.
	f.git.Write(t, "journy.py", []byte("pass\n"))
	const file = ".oberth/build.yaml"
	for _, tc := range []struct{ command, code, path string }{
		{`["python3"]` + "\n      args: [journy.py]", "script_missing", "journy.py"},
		{`["./scripts/start.sh"]`, "script_mode", "scripts/start.sh"},
		{`["bash", "scripts/start.sh"]`, "", ""},
		{`["/work/shared/generated"]`, "", ""},
	} {
		t.Run(tc.code+tc.command, func(t *testing.T) {
			document := strings.Replace(composedWorkflow, `["true"]`, tc.command, 1)
			f.git.Write(t, file, []byte(document))
			client, out, diag := f.revokeApplication(t)
			client.directory = f.git.Work
			code := client.run(t.Context(), []string{"check", "--repo", gittest.Repository, "--local", file, "--json"})
			var result apicontract.RunCheckResult
			if err := json.Unmarshal(out.Bytes(), &result); err != nil || code != 0 || !result.OK || result.CommitSHA == nil || *result.CommitSHA != sha {
				t.Fatal("wrong inspection", code, err, out.String(), diag.String())
			}
			assertScriptAdvice(t, result, tc.code, tc.path)
		})
	}
}

func assertScriptAdvice(t *testing.T, result apicontract.RunCheckResult, want, path string) {
	t.Helper()
	var seen []string
	for _, finding := range result.Findings {
		if strings.HasPrefix(finding.Code, "script_") {
			if !finding.Advisory || !strings.Contains(finding.Remedy, path) {
				t.Fatal(finding)
			}
			seen = append(seen, finding.Code)
		}
	}
	if strings.Join(seen, ",") != want {
		t.Fatalf("want %q, got %+v", want, result.Findings)
	}
}

func TestPushScriptAdviceReadsQuarantine(t *testing.T) {
	f := composeFixture(t, composeBinary(t))
	f.prepareCommit(t)
	f.git.Write(t, ".oberth/build.yaml", []byte(strings.Replace(composedWorkflow, `["true"]`, `["./bin/new-script"]`, 1)))
	f.git.Write(t, "bin/new-script", []byte("echo test\n"))
	sha := f.git.CommitFile(t, "add non-executable script")
	f.prepareAdministrator(t)
	cancel, done := f.run(t)
	defer cancel()
	f.checkStarting(t, done)
	f.waitStarted(t, done)
	f.bindClient(t)
	f.git.Git(t, f.git.Work, "push", "oberth", "HEAD:refs/heads/script", "-o", "oberth.run=1", "-o", "oberth.assist=0")
	run := f.waitMatchingRun(t, func(r stateport.Run) bool { return r.Ref == "refs/heads/script" && r.Origin.WorkflowUID != "" })
	for _, finding := range run.Findings {
		if run.Admission.CommitSHA == sha && finding.Advisory && finding.Code == "script_mode" && strings.Contains(finding.Remedy, "bin/new-script") {
			return
		}
	}
	t.Fatalf("no script mode advice on pushed commit %s: %+v", sha, run.Findings)
}
