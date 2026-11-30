package assistpatch

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"k8s.io/utils/clock"
)

func TestReviewTrackedPolicyHonorsDeadline(t *testing.T) {
	const count = MaxInventory
	var rules strings.Builder
	for i := 0; i < 5400; i++ {
		fmt.Fprintf(&rules, "x%04d\n", i)
	}
	tree := map[string]int64{".gitignore": 0100644}
	var archive bytes.Buffer
	gz := gzip.NewWriter(&archive)
	tw := tar.NewWriter(gz)
	ruleBytes := []byte(rules.String())
	if err := tw.WriteHeader(&tar.Header{Name: ".gitignore", Typeflag: tar.TypeReg, Mode: 0444, Size: int64(len(ruleBytes))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(ruleBytes); err != nil {
		t.Fatal(err)
	}
	for i := 1; i < count; i++ {
		name := fmt.Sprintf("f%05d", i)
		tree[name] = 0100644
		if err := tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0444}); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	start := (clock.RealClock{}).Now()
	base, err := ReadBase(ctx, bytes.NewReader(archive.Bytes()), nil, tree)
	t.Logf("entries=%d rules_bytes=%d duration=%s err=%v context=%v ignored_tracked=%d", len(tree), len(ruleBytes), (clock.RealClock{}).Since(start), err, ctx.Err(), len(base.IgnoredTracked))
	if ctx.Err() != nil && err == nil {
		t.Fatal("C tracked-policy scan returned success after collection deadline")
	}
	if err != nil {
		t.Fatal("bounded C tracked-policy scan did not finish within deadline", err)
	}
}
