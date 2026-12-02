package installer_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/installer"
)

func TestLogRetentionBudgetRefusalAndReview(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		budget any
		size   string
		fits   bool
	}{
		{int64(2 << 30), "7776Mi", true}, {int64(2 << 30), "8153726975", false},
		{int64(8 << 30), "10Gi", false}, {0, "10Gi", false}, {-1, "10Gi", false},
		{1.5, "10Gi", false}, {"2147483648", "10Gi", false}, {int64(1 << 30), "10Gi", true},
	} {
		f := setup(t)
		f.choices.Values = map[string]any{"logs": map[string]any{"retention_budget_bytes": tc.budget}, "storage": map[string]any{"size": tc.size}}
		p, err := f.engine.Prepare(t.Context(), f.release, f.choices)
		if !tc.fits {
			var problem *installer.Problem
			if !errors.As(err, &problem) || len(f.charts.Previews) != 0 || len(problem.Reason) > 40 || len(problem.Remedy) > 120 {
				t.Fatal("bad budget reached Preview", tc, err)
			}
			continue
		}
		if err != nil {
			t.Fatal(tc, err)
		}
		origins := f.charts.Previews[0].Values["statusOrigins"].(map[string]any)
		if origins["log retention budget bytes"] != "chosen" {
			t.Fatal("budget choice origin lost", origins)
		}
		count := 0
		for _, line := range p.Review() {
			if strings.HasPrefix(line, "Log retention:") {
				count++
			}
		}
		p.Close()
		if count != 1 {
			t.Fatal("budget review row missing or duplicated", count)
		}
	}
}

func TestDefaultLogRetentionReviewUsesIntegerBytes(t *testing.T) {
	t.Parallel()
	f := setup(t)
	p, err := f.engine.Prepare(t.Context(), f.release, f.choices)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	want := "Log retention: 2147483648 bytes (logs.retention_budget_bytes)"
	count := 0
	for _, line := range p.Review() {
		if !strings.HasPrefix(line, "Profile: ") && len([]rune(line)) > 80 {
			t.Fatalf("default Review line exceeds 80 columns: %q", line)
		}
		if strings.HasPrefix(line, "Log retention:") {
			count++
			if line != want {
				t.Fatalf("default budget: %q", line)
			}
		}
	}
	if count != 1 {
		t.Fatalf("default budget row count %d", count)
	}
	origins := f.charts.Previews[0].Values["statusOrigins"].(map[string]any)
	if origins["log retention budget bytes"] == "chosen" {
		t.Fatal(origins)
	}
}
