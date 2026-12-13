package argojob

import (
	"context"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"io"
	"strings"
	"testing"
)

func TestOversizedIgnoreFailureCached(t *testing.T) {
	f := newPatchFixture(t)
	f.base = patchArchive(t, map[string]string{".gitignore": strings.Repeat("x", assistpatch.MaxFile+1)})
	source, reads := f.e.config.AssistSource, 0
	f.e.config.AssistSource = func(ctx context.Context, b sourcecontract.Binding) (io.ReadCloser, map[string]int64, error) {
		reads++
		return source(ctx, b)
	}
	f.deliver(t, "first")
	f.deliver(t, "second")
	if reads != 1 {
		t.Fatalf("fixed source refusal reread archive %d times; want 1", reads)
	}
}
