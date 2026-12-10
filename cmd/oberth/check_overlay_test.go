//go:build linux

package main

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestCheckRefusesUnselectedOverlays(t *testing.T) {
	f := composeFixture(t, composeBinary(t))
	f.prepareCommit(t)
	cancel, done := f.run(t)
	defer cancel()
	f.checkStarting(t, done)
	f.waitStarted(t, done)
	caller := apicontract.Caller{Actor: f.joinedActor(t)}
	for _, tc := range []struct {
		name    string
		files   []apicontract.RunCheckArgsFilesItem
		refused bool
	}{
		{name: "no overlay"},
		{name: "selected", files: []apicontract.RunCheckArgsFilesItem{{Path: ".oberth/build.yaml", Content: composedWorkflow}}},
		{name: "optional", files: []apicontract.RunCheckArgsFilesItem{{Path: ".oberth/walk-vm.yaml", Content: "not a workflow"}}, refused: true},
		{name: "mixed", files: []apicontract.RunCheckArgsFilesItem{{Path: ".oberth/build.yaml", Content: composedWorkflow}, {Path: ".oberth/walk-vm.yaml", Content: "not a workflow"}}, refused: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			call, err := f.owners.service.PrepareRunCheck(t.Context(), caller, apicontract.RunCheckArgs{Repo: gittest.Repository, Ref: "main", Files: tc.files})
			if err != nil {
				t.Fatal(err)
			}
			result, err := call(t.Context())
			if tc.refused {
				assertUnselectedOverlay(t, result, err)
			} else if err != nil || result.Plan == nil || result.SelectedFile == nil || *result.SelectedFile != ".oberth/build.yaml" {
				t.Fatalf("default inspection changed: %+v, %v", result, err)
			}
		})
	}
}

func assertUnselectedOverlay(t *testing.T, result apicontract.RunCheckResult, err error) {
	t.Helper()
	if err == nil {
		t.Fatalf("silently inspected another file: %+v", result)
	}
	p := publicerr.Classify(err)
	if p.Code() != publicerr.InvalidInput || p.Reason() != "Local file is not selected." {
		t.Fatalf("wrong refusal: %v", err)
	}
	for _, text := range []string{".oberth/walk-vm.yaml", ".oberth/build.yaml", "oberth.file"} {
		if !strings.Contains(err.Error(), text) {
			t.Fatalf("unselected overlay omits %q: %v", text, err)
		}
	}
}

func TestReviewCheckRefusalPushRecipe(t *testing.T) {
	f := composeFixture(t, composeBinary(t))
	f.prepareCommit(t)
	cancel, done := f.run(t)
	defer cancel()
	f.checkStarting(t, done)
	f.waitStarted(t, done)
	call, err := f.owners.service.PrepareRunCheck(t.Context(), apicontract.Caller{Actor: f.joinedActor(t)}, apicontract.RunCheckArgs{Repo: gittest.Repository, Ref: "main", Files: []apicontract.RunCheckArgsFilesItem{{Path: ".oberth/walk-vm.yaml", Content: composedWorkflow}}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = call(t.Context())
	if err == nil {
		t.Fatal("unselected overlay did not refuse")
	}
	p := publicerr.Classify(err)
	if p.Reason() != "Local file is not selected." {
		t.Fatal(err)
	}
	fields := strings.Fields(strings.ReplaceAll(p.Remedy(), "<file>", ".oberth/walk-vm.yaml"))
	var options []string
	for n := 0; n+1 < len(fields); n++ {
		if fields[n] == "-o" {
			options = append(options, strings.TrimSuffix(fields[n+1], "."))
		}
	}
	if len(options) == 0 {
		t.Fatal("remedy has no push option", p.Remedy())
	}
	if _, err := gitcache.ParsePushOptions([]string{"oberth.run=1", "oberth.file=.oberth/walk-vm.yaml"}); err != nil {
		t.Fatal("fixture with required run option refused", err)
	}
	parsed, err := gitcache.ParsePushOptions(options)
	if err != nil {
		t.Fatalf("printed remedy %q supplies %q, rejected by push parser: %v", p.Remedy(), options, err)
	}
	if !parsed.Run || parsed.File != ".oberth/walk-vm.yaml" {
		t.Fatalf("printed remedy did not select the local file: %+v", parsed)
	}
}
