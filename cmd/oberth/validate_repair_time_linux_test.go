//go:build linux

package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
)

func TestComposedCheckRepairTimeUsesConfiguredWindows(t *testing.T) {
	f := composeFixture(t, composeBinary(t))
	f.config.Assist.NoticeTTLSeconds = 90
	f.config.Assist.TTLSeconds = 1200
	f.config.Assist.DefaultTTLSeconds = 1200
	f.prepareCommit(t)
	cancel, done := f.run(t)
	defer cancel()
	f.checkStarting(t, done)
	f.waitStarted(t, done)
	f.bindClient(t)
	f.git.Write(t, "change.txt", []byte("inspect branch deadlines\n"))
	f.git.CommitFile(t, "deadline inspection")
	if output, err := f.pushResult(t, "refs/heads/deadlines"); err != nil {
		t.Fatal(output, err)
	}
	for _, ref := range []string{"main", "deadlines"} {
		for _, run := range []int{3989, 3990} {
			checkComposedRepairTime(t, f, ref, run)
		}
	}
}

func checkComposedRepairTime(t *testing.T, f *composedFixture, ref string, run int) {
	t.Helper()
	document := strings.Replace(composedWorkflow, "spec:\n", fmt.Sprintf("spec:\n  activeDeadlineSeconds: %d\n", run), 1)
	document = strings.Replace(document, "    container:\n", "    activeDeadlineSeconds: 2700\n    container:\n", 1)
	call, err := f.owners.service.PrepareRunCheck(t.Context(), apicontract.Caller{Actor: f.joinedActor(t)}, apicontract.RunCheckArgs{Repo: gittest.Repository, Ref: ref, Files: []apicontract.RunCheckArgsFilesItem{{Path: ".oberth/build.yaml", Content: document}}})
	if err != nil {
		t.Fatal(err)
	}
	result, err := call(t.Context())
	if err != nil || !result.OK {
		t.Fatal(result, err)
	}
	count := 0
	for _, finding := range result.Findings {
		if finding.Code == "repair_time" {
			count++
			if !finding.Advisory {
				t.Fatal(finding)
			}
		}
	}
	if count != boolInt(ref == "deadlines" && run < 3990) {
		t.Fatal(ref, run, result.Findings)
	}
}
