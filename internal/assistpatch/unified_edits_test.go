package assistpatch

import (
	"bytes"
	"testing"
)

func TestUnifiedLineEditsRoundTripAndMinimum(t *testing.T) {
	files := smallLineFiles(3)
	for _, before := range files {
		for _, after := range files {
			a, b := splitPatchLines(before), splitPatchLines(after)
			edits, ok := compareLines(a, b, false)
			if !ok || len(edits) != referenceUnifiedDistance(a, b) {
				t.Fatalf("unified distance %q -> %q: %v, %v", before, after, edits, ok)
			}
			if got := applyLineEdits(a, b, edits, 1<<len(edits)-1); !bytes.Equal(got, after) {
				t.Fatalf("unified script %q -> %q produced %q", before, after, got)
			}
		}
	}
}

// LCS supplies an independent insertion/deletion-distance oracle.
func referenceUnifiedDistance(a, b patchLines) int {
	previous := make([]int, b.count()+1)
	for i := 0; i < a.count(); i++ {
		next := make([]int, b.count()+1)
		for j := 0; j < b.count(); j++ {
			next[j+1] = max(previous[j+1], next[j])
			if bytes.Equal(a.span(i, i+1), b.span(j, j+1)) {
				next[j+1] = previous[j] + 1
			}
		}
		previous = next
	}
	return a.count() + b.count() - 2*previous[b.count()]
}

func TestUnifiedComparisonWorkBound(t *testing.T) {
	lines := splitPatchLines([]byte("a\nb\n"))
	c := lineComparison{before: lines, after: lines, work: 1}
	if _, ok := c.edits(); ok {
		t.Fatal("insertion/deletion matching ignored its comparison-work budget")
	}
}
