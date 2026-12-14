package service_test

import (
	"context"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"strings"
	"testing"
)

func TestHintR2DeliveredServerAdvice(t *testing.T) {
	f := setup(t)
	r := f.seed(stepmodel.RunPassed)
	nextSnapshot(&r)
	f.store.native.SeedRun(r)
	before, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID})
	if err != nil {
		t.Fatal(err)
	}
	requireNextAdvice(t, before.RunSummary, "oberth promote "+head)
	result := promote(t, f)
	checkFastForwardRecord(t, f, result)
	reads := 0
	f.source.File = func(context.Context, string, string) (gitport.Ref, gitport.File, error) {
		reads++
		return gitport.Ref{Name: "refs/heads/main", ObjectSHA: head, CommitSHA: head}, gitport.File{Bytes: []byte("uplinks_may_promote: true\n")}, nil
	}
	after, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID})
	if err != nil {
		t.Fatal(err)
	}
	requireNextAdvice(t, after.RunSummary, "oberth log "+r.ID)
	other := r
	other.ID = "abcdef01000000000000000000000002"
	other.Ref = "refs/heads/other"
	sha := strings.Repeat("c", 40)
	other.CommitSHA = &sha
	other.ObjectSHA = sha
	f.store.native.SeedRun(other)
	unrelated, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: other.ID})
	if err != nil {
		t.Fatal(err)
	}
	requireNextAdvice(t, unrelated.RunSummary, "oberth promote "+sha)
	if reads != 1 {
		t.Fatal("delivery should refresh once, then retain bounded cache reuse", reads)
	}
}
