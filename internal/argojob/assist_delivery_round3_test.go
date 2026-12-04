package argojob

import (
	"bytes"
	"context"
	"io"
	"testing"

	"github.com/oberthci/oberth/internal/sourcecontract"
)

func TestFreshAssistPolicyRetriesTransientFailure(t *testing.T) {
	for _, archive := range []bool{false, true} {
		t.Run(map[bool]string{false: "source fetch", true: "archive read"}[archive], func(t *testing.T) {
			checkFreshAssistPolicyRetry(t, archive)
		})
	}
}

func checkFreshAssistPolicyRetry(t *testing.T, archive bool) {
	t.Helper()
	f := newPatchFixture(t)
	f.base = patchArchive(t, map[string]string{"a": "C a\n", ".gitignore": "cache/\n"})
	source, reads := f.e.config.AssistSource, 0
	f.e.config.AssistSource = func(ctx context.Context, b sourcecontract.Binding) (io.ReadCloser, map[string]int64, error) {
		reads++
		if reads == 1 {
			if archive {
				return io.NopCloser(bytes.NewReader([]byte("truncated"))), map[string]int64{}, nil
			}
			return nil, nil, io.ErrUnexpectedEOF
		}
		return source(ctx, b)
	}
	body, manifest := f.deliver(t, "failed")
	if !bytes.Equal(body, f.base) || len(manifest) != 0 {
		t.Fatal("transient policy failure changed source or enabled capture")
	}
	for _, pod := range []string{"recovered", "cached"} {
		body, manifest = f.deliver(t, pod)
		if !bytes.Equal(body, f.base) {
			t.Fatal("policy recovery changed sealed source")
		}
		checkFreshAssistPolicyManifest(t, manifest, pod)
	}
	if reads != 2 {
		t.Fatal("transient failure was cached or successful policy was not cached", reads)
	}
}
