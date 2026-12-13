//go:build linux

package main

import (
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// A scheduled child with a default-branch-only grant is admitted again when it
// fires. A value absent at that moment must still give a recorded, released run.
func TestComposedScheduledChildWithAbsentValueIsRecorded(t *testing.T) {
	f := composeFixture(t, composeBinary(t))
	backend := f.secretBackend(t)
	f.prepareSecretCommit(t)
	doc := f.git.Git(t, f.git.Work, "show", "HEAD:.oberth/build.yaml")
	commit := f.prepareScheduledDocument(t, doc)
	f.prepareAdministrator(t)
	cancel, done := f.run(t)
	defer cancel()
	f.checkStarting(t, done)
	f.waitStarted(t, done)
	f.putConditionalFixtures(t)
	parent := f.scheduledParent(t, commit)
	removed := 0
	for path := range backend.Resources {
		if strings.HasSuffix(path, "/registry/key") {
			delete(backend.Resources, path)
			removed++
		}
	}
	if removed == 0 {
		t.Fatal("fixture stored no value")
	}
	child := f.fireScheduledChild(t, parent, "901")
	recorded, suspended := false, true
	for i := 0; i < 100 && (!recorded || suspended); i++ {
		rows, err := f.owners.c.store.Runs(t.Context(), stateport.RunFilter{Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		recorded = len(rows) > 0
		w, err := f.argo.ArgoprojV1alpha1().Workflows(f.config.PipelineNamespace).Get(t.Context(), child.Name, meta.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		suspended = w.Spec.Suspend != nil && *w.Spec.Suspend
		time.Sleep(100 * time.Millisecond) //nolint:forbidigo // Poll the live composed server after readiness.
	}
	t.Log("recorded:", recorded, "still suspended:", suspended)
	if !recorded || suspended {
		t.Fatal("scheduled child has no run and hangs suspended")
	}
}
