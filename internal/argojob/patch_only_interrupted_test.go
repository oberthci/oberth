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
	calls int
}

func (c *interruptedSubmissionContext) Err() error {
	c.calls++
	if c.calls >= 4 {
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
	ctx := &interruptedSubmissionContext{Context: t.Context()}
	if err := o.applySubmission(ctx, &c); err == nil {
		t.Fatal("interrupted write succeeded")
	}
	for name, want := range map[string]string{"a": "fixed a\n", "b": "C b\n"} {
		got, err := os.ReadFile(filepath.Join(o.sourceRoot(), name))
		if err != nil || string(got) != want {
			t.Fatal("interruption fixture wrong", name, string(got), err)
		}
	}
	for _, op := range []string{"preview", "capture"} {
		if _, err := o.patchValue(t.Context(), op); err == nil {
			t.Fatal("incomplete submission exported", op)
		}
	}
	if f := o.checkRerun(t.Context()); f == nil {
		t.Fatal("incomplete submission dispatched")
	}
	o.unseal()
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
