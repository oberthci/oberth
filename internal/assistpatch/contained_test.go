package assistpatch

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestFoldContainedHunks(t *testing.T) {
	for _, tc := range []struct {
		name, before, accepted, candidate string
		contained                         bool
	}{
		{"separated replacements", "a\nb\nc\nd\n", "A\nb\nc\nD\n", "A\nb\nc\nd\n", true},
		{"adjacent replacements", "a\nb\nc\n", "A\nB\nc\n", "A\nb\nc\n", true},
		{"insertions", "a\nb\n", "new\na\nb\nlast\n", "new\na\nb\n", true},
		{"deletions", "a\nb\nc\nd\n", "b\nc\n", "b\nc\nd\n", true},
		{"adjacent deletions", "a\nb\nc\n", "c\n", "b\nc\n", true},
		{"inserted subset", "a\n", "X\nY\na\n", "X\na\n", true},
		{"inserted subsequence", "a\n", "X\nY\nZ\na\n", "X\nZ\na\n", true},
		{"empty existing file", "", "X\nY\n", "X\n", true},
		{"no final newline", "a\nb\nc", "A\nb\nC", "A\nb\nc", true},
		{"repeated lines", "same\nsame\nsame\nsame\n", "A\nsame\nsame\nD\n", "A\nsame\nsame\nsame\n", true},
		{"insert and delete", "a\nb\nc\nd\n", "X\na\nb\nc\n", "X\na\nb\nc\nd\n", true},
		{"replacement and adjacent deletion", "a\nb\nc\n", "A\nc\n", "A\nb\nc\n", true},
		{"different overlap", "a\nb\nc\n", "A\nb\nC\n", "other\nb\nc\n", false},
		{"additional hunk", "a\nb\nc\n", "A\nb\nc\n", "A\nB\nc\n", false},
		{"replacement is not deletion", "a\nb\n", "A\nb\n", "b\n", false},
		{"different insertion", "a\n", "X\na\n", "Y\na\n", false},
		{"insertion order", "a\n", "X\nY\na\n", "Y\nX\na\n", false},
		{"insertion multiplicity", "a\n", "X\na\n", "X\nX\na\n", false},
		{"matching then conflicting", "a\nb\nc\n", "A\nb\nC\n", "A\nb\nother\n", false},
		{"same text at wrong line", "a\nb\na\n", "X\nb\na\n", "a\nb\nX\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkContainedFold(t, []File{{Data: []byte(tc.before)}, {Data: []byte(tc.accepted)}, {Data: []byte(tc.candidate)}}, tc.contained)
		})
	}
}

func TestFoldContainedUnknownDeliveredPreimage(t *testing.T) {
	base := File{Data: []byte("a\nb\nc\n")}
	accepted := File{Data: []byte("A\nb\nC\n")}
	first, err := Empty().Fold(1, Capture{Changes: map[string]Change{"f": {Before: base.Stamp(), File: accepted}}}, map[string]File{"f": base}, nil)
	if err != nil {
		t.Fatal(err)
	}
	// This is a subset relative to base, but reverts the delivered first-line fix.
	delivered := File{Data: []byte("A\nb\nc\n")}.Stamp()
	capture := Capture{Delivered: map[string]Stamp{"f": delivered}, Changes: map[string]Change{
		"f": {Before: delivered, File: File{Data: []byte("a\nb\nC\n")}},
	}}
	if _, err := first.Fold(2, capture, map[string]File{"f": base}, nil); err == nil {
		t.Fatal("unknown delivered bytes permitted a revert")
	}
}

func TestFoldContainedMaxFile(t *testing.T) {
	base := []byte("a\n" + strings.Repeat("x\n", (MaxFile-4)/2) + "z\n")
	accepted, candidate := bytes.Clone(base), bytes.Clone(base)
	accepted[0], candidate[0], accepted[len(accepted)-2] = 'A', 'A', 'Z'
	checkContainedFold(t, []File{{Data: base}, {Data: accepted}, {Data: candidate}}, true)
}

func TestContainmentComparisonBounds(t *testing.T) {
	base := File{Data: []byte(strings.Repeat("a\n", maxContainmentEdits+1))}
	accepted := File{Data: []byte(strings.Repeat("B\n", maxContainmentEdits+1))}
	candidate := File{Data: append([]byte("B\n"), base.Data[2:]...)}
	checkContainedFold(t, []File{base, accepted, candidate}, false)
	s := splitPatchLines([]byte("a\nb\n"))
	c := lineComparison{before: s, after: s, work: 1}
	if _, _, ok := c.match(0, 0); ok || c.work != -1 {
		t.Fatal("comparison work budget was ignored", c.work)
	}
}

func TestContainmentSubsetWorkBound(t *testing.T) {
	s := splitPatchLines([]byte("a\nb\n"))
	c := lineComparison{after: s, work: 1}
	if states := c.advance([]int{0}, s, 0, 2); len(states) != 0 || c.work != -1 {
		t.Fatal("subset work budget was ignored", states, c.work)
	}
}

func TestFoldContainedModeAndContent(t *testing.T) {
	base := File{Data: []byte("base\n")}
	accepted := File{Data: []byte("fixed\n"), Exec: true}
	for name, candidate := range map[string]File{
		"content only": {Data: accepted.Data},
		"mode only":    {Data: base.Data, Exec: true},
		"identical":    accepted,
	} {
		t.Run(name, func(t *testing.T) {
			checkContainedFold(t, []File{base, accepted, candidate}, true)
		})
	}
}

func checkContainedFold(t *testing.T, files []File, contained bool) {
	t.Helper()
	base := map[string]File{"f": files[0]}
	capture := Capture{Changes: map[string]Change{"f": {Before: files[0].Stamp(), File: files[1]}}}
	first, err := Empty().Fold(1, capture, base, nil)
	if err != nil {
		t.Fatal(err)
	}
	capture.Changes["f"] = Change{Before: files[0].Stamp(), File: files[2]}
	second, err := first.Fold(2, capture, base, nil)
	if !contained {
		if err == nil || publicerr.Classify(err).Reason() != "patch conflicts with earlier fix" || publicerr.Classify(err).Remedy() != "Push your reviewed patch for a fresh run." {
			t.Fatal("conflict lost refusal or remedy", err)
		}
		return
	}
	if err != nil {
		t.Fatal("contained change refused", err)
	}
	want := first.Metadata
	want.Version = 2
	if !bytes.Equal(second.Patch, first.Patch) || !reflect.DeepEqual(second.Metadata, want) || second.Chain != foldChain(first.Chain, 2, first.Metadata.Digest) {
		t.Fatal("contained change altered exact patch or cycle binding", second)
	}
}
