package argojob

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/oberthci/oberth/internal/assistpatch"
)

// Cancel at the second replacement, after both preimages and the first write.
type interruptedSubmissionContext struct {
	context.Context
	calls, stopAfter int
}

func (c *interruptedSubmissionContext) Err() error {
	c.calls++
	if c.calls >= c.stopAfter {
		return context.Canceled
	}
	return c.Context.Err()
}

func TestPatchOnlyInterruptedSubmissionNeedsExactRetry(t *testing.T) {
	o := patchOnlyOwner(t)
	defer o.close()
	if err := os.WriteFile(filepath.Join(o.sourceRoot(), "b"), []byte("C b\n"), 0600); err != nil {
		t.Fatal(err)
	}
	c := assistpatch.Capture{Changes: map[string]assistpatch.Change{}}
	for _, p := range []string{"a", "b"} {
		c.Changes[p] = assistpatch.Change{Before: assistpatch.File{Data: []byte("C " + p + "\n")}.Stamp(), File: assistpatch.File{Data: []byte("fixed " + p + "\n")}}
	}
	ctx := &interruptedSubmissionContext{Context: t.Context(), stopAfter: 4}
	if err := o.applySubmission(ctx, &c); err == nil {
		t.Fatal("interrupted write succeeded")
	}
	checkSubmittedFiles(t, o.sourceRoot(), map[string]string{"a": "fixed a\n", "b": "C b\n"})
	for _, op := range []string{"preview", "capture"} {
		if _, err := o.patchValue(t.Context(), op); err == nil {
			t.Fatal("incomplete submission exported", op)
		}
	}
	if f := o.checkRerun(t.Context()); f == nil {
		t.Fatal("incomplete submission dispatched")
	}
	o.unseal()
	different := assistpatch.Capture{Changes: map[string]assistpatch.Change{"new": {File: assistpatch.File{Data: []byte("other\n")}}}}
	if err := o.applySubmission(t.Context(), &different); err == nil {
		t.Fatal("different retry forgot interrupted writes")
	}
	if err := o.applySubmission(t.Context(), &c); err != nil {
		t.Fatal("exact retry failed", err)
	}
	if _, err := o.patchValue(t.Context(), "capture"); err != nil {
		t.Fatal(err)
	}
	if f := o.checkRerun(t.Context()); f != nil {
		t.Fatal("completed retry refused", f)
	}
}

func TestPatchOnlyCanceledBeforeWriteLeavesPlainRerun(t *testing.T) {
	o := patchOnlyOwner(t)
	defer o.close()
	c := assistpatch.Capture{Changes: map[string]assistpatch.Change{"a": {Before: assistpatch.File{Data: []byte("C a\n")}.Stamp(), File: assistpatch.File{Data: []byte("fixed\n")}}}}
	ctx := &interruptedSubmissionContext{Context: t.Context(), stopAfter: 2}
	if err := o.applySubmission(ctx, &c); err == nil {
		t.Fatal("cancellation ignored")
	}
	if value, err := o.patchValue(t.Context(), "capture"); err != nil || len(value.(assistpatch.Capture).Changes) != 0 {
		t.Fatal("canceled submission became pending", err)
	}
	if f := o.checkRerun(t.Context()); f != nil {
		t.Fatal("canceled submission blocked plain rerun", f)
	}
}

func checkSubmittedFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, want := range files {
		got, err := os.ReadFile(filepath.Join(root, name))
		if err != nil || string(got) != want {
			t.Fatal("source contents differ", name, string(got), err)
		}
	}
}
