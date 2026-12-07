package installer

import (
	"errors"
	"testing"
)

func TestChartErrorKeepsOtherFailures(t *testing.T) {
	for _, detail := range []string{
		"permission denied",
		"- at '/other/ttl_seconds': maximum: got 14,401, want 14,400",
		"- at '/assist/ttl_seconds': maximum: got 14,402, want 14,401",
		"- at '/other/default_ttl_seconds': minimum: got 59, want 60",
		"- at '/assist/default_ttl_seconds': type: got string, want integer",
		"- at '/assist/default_ttl_seconds': minimum: got 59, want 90",
		"- at '/assist/ttl_seconds': minimum: got 0, want 2",
	} {
		cause := errors.New(detail)
		var got *Problem
		if !errors.As(chartError("chart", cause), &got) || got.Code != "chart" || !errors.Is(got, cause) || got.Detail != "Native diagnostic withheld; inspect the operation's status and operator logs." {
			t.Fatal("unrelated chart failure was reclassified or lost its cause", got)
		}
	}
	cause := errors.New("assist.default_ttl_seconds must not exceed assist.ttl_seconds")
	var got *Problem
	if !errors.As(chartError("cluster", cause), &got) || got.Code != "cluster" || !errors.Is(got, cause) {
		t.Fatal("non-chart failure was reclassified or lost its cause", got)
	}
	saved := NewProblem("choices", cause, "")
	var preserved *Problem
	if !errors.As(chartError("chart", saved), &preserved) || preserved.Code != saved.Code || !errors.Is(preserved, saved) {
		t.Fatal("an existing refusal was replaced")
	}
}
