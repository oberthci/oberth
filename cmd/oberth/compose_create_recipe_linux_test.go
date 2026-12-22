//go:build linux

package main

import (
	"strings"
	"sync/atomic"
	"testing"

	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	ktest "k8s.io/client-go/testing"
)

func TestComposedRefusedManualPushRecipeSelectsSameWorkflow(t *testing.T) {
	t.Parallel()
	f := composeFixture(t, composeBinary(t))
	f.prepareCommit(t)
	f.git.Write(t, ".oberth/walk.yaml", []byte(composedWorkflow))
	f.git.CommitFile(t, "manual workflow")
	var refused atomic.Bool
	refused.Store(true)
	f.argo.PrependReactor("create", "workflows", func(ktest.Action) (bool, runtime.Object, error) {
		if refused.Load() {
			return true, nil, apierrors.NewServiceUnavailable("fixture webhook unavailable")
		}
		return false, nil, nil
	})
	cancel, done := f.run(t)
	defer cancel()
	f.checkStarting(t, done)
	f.waitStarted(t, done)
	f.bindClient(t)
	output, err := f.pushResult(t, "refs/heads/manual-refused", "-o", "oberth.run=1", "-o", "oberth.file=.oberth/walk.yaml")
	if err != nil {
		t.Fatal(output, err)
	}
	row := f.waitRun(t, func(r stateport.Run) bool { return r.Status == stepmodel.RunFailed })
	if row.Admission.SelectedFile != ".oberth/walk.yaml" {
		t.Fatal(row.Admission.SelectedFile)
	}
	recipe, options := printedPushOptions(t, output)
	var args []string
	parsed, err := gitcache.ParsePushOptions(options)
	if err != nil || !parsed.Run || parsed.File != row.Admission.SelectedFile {
		t.Fatal("printed recipe changed selection", recipe, parsed, err)
	}
	for _, option := range options {
		args = append(args, "-o", option)
	}
	refused.Store(false)
	f.git.Write(t, "followup", []byte("follow printed recipe"))
	f.git.CommitFile(t, "followup")
	output, err = f.pushResult(t, "refs/heads/manual-followup", args...)
	if err != nil {
		t.Fatal(output, err)
	}
	next := f.waitMatchingRun(t, func(r stateport.Run) bool { return r.ID != row.ID && r.Origin.WorkflowUID != "" })
	if next.Admission.SelectedFile != row.Admission.SelectedFile {
		t.Fatal("recipe selected a different workflow", next.Admission.SelectedFile)
	}
}

// printedPushOptions returns the -o values of the printed push recipe; the
// only quoted value is a path without spaces.
func printedPushOptions(t *testing.T, output string) (string, []string) {
	t.Helper()
	_, recipe, ok := strings.Cut(output, "Push a new commit with ")
	if !ok {
		t.Fatal("missing push recipe", output)
	}
	recipe, _, _ = strings.Cut(recipe, "\n")
	recipe = strings.TrimSuffix(strings.TrimSpace(recipe), ".")
	var options []string
	for _, word := range strings.Fields(recipe) {
		if word != "-o" {
			options = append(options, strings.Trim(word, "'"))
		}
	}
	return recipe, options
}
