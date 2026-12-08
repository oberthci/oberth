package assistpatch

import (
	"bytes"
	"testing"
)

func TestLineEditsRoundTripAndMinimum(t *testing.T) {
	files := smallLineFiles(3)
	for _, before := range files {
		for _, after := range files {
			checkLineEdits(t, before, after)
		}
	}
}

func smallLineFiles(depth int) [][]byte {
	files := [][]byte{nil}
	layer := [][]byte{nil}
	for at := 0; at < depth; at++ {
		next := [][]byte{}
		for _, prefix := range layer {
			for _, suffix := range []string{"a\n", "b\n", "\n"} {
				next = append(next, append(bytes.Clone(prefix), suffix...))
			}
		}
		files = append(files, next...)
		layer = next
	}
	return files
}

func checkLineEdits(t *testing.T, before, after []byte) {
	t.Helper()
	a, b := splitPatchLines(before), splitPatchLines(after)
	edits, ok := lineEdits(a, b)
	if !ok || len(edits) != referenceLineDistance(a, b) {
		t.Fatalf("edit distance %q -> %q: %v, %v", before, after, edits, ok)
	}
	result := applyLineEdits(a, b, edits, 1<<len(edits)-1)
	if !bytes.Equal(result, after) {
		t.Fatalf("edit reconstruction %q -> %q produced %q: %v", before, after, result, edits)
	}
}

func applyLineEdits(a, b patchLines, edits []lineEdit, mask int) []byte {
	var result []byte
	at := 0
	for i, h := range edits {
		if mask&(1<<i) == 0 {
			continue
		}
		result = append(result, a.span(at, h.beforeStart)...)
		result = append(result, b.span(h.afterStart, h.afterEnd)...)
		at = h.beforeEnd
	}
	result = append(result, a.span(at, a.count())...)
	return result
}

func TestLineSubsetMembership(t *testing.T) {
	files := smallLineFiles(2)
	for _, before := range files {
		for _, after := range files {
			a, b := splitPatchLines(before), splitPatchLines(after)
			edits, ok := lineEdits(a, b)
			if !ok {
				t.Fatal("small edit script exceeded bounds")
			}
			allowed := map[string]bool{}
			for mask := 0; mask < 1<<len(edits); mask++ {
				allowed[string(applyLineEdits(a, b, edits, mask))] = true
			}
			for _, candidate := range files {
				if got := containedLines(before, after, candidate); got != allowed[string(candidate)] {
					t.Fatalf("subset %q -> %q, candidate %q: %v", before, after, candidate, got)
				}
			}
		}
	}
}

// An independent full matrix is practical for the tiny exhaustive test inputs.
func referenceLineDistance(a, b patchLines) int {
	previous := make([]int, b.count()+1)
	for i := range previous {
		previous[i] = i
	}
	for i := 0; i < a.count(); i++ {
		next := make([]int, b.count()+1)
		next[0] = i + 1
		for j := 0; j < b.count(); j++ {
			replace := 1
			if bytes.Equal(a.span(i, i+1), b.span(j, j+1)) {
				replace = 0
			}
			next[j+1] = min(previous[j+1]+1, next[j]+1, previous[j]+replace)
		}
		previous = next
	}
	return previous[b.count()]
}
