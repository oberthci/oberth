package assistpatch

import (
	"bytes"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"strings"
	"testing"
	"unicode/utf8"
)

func readState(text string) State {
	s := Empty()
	s.Patch = []byte(text)
	s.Metadata = model.AssistPatch{State: "sealed", Digest: sourcecontract.Digest(s.Patch), Size: int64(len(s.Patch)), Files: []string{"file"}, Version: 2}
	return s
}
func TestAssistPatchPagesBindDigest(t *testing.T) {
	s := readState(strings.Repeat("a", PageBytes) + "é tail\n")
	first, err := Page(s, ReadRequest{}, nil)
	if err != nil || len(first.Patch) != PageBytes || first.Next == nil || *first.Next != PageBytes {
		t.Fatal("first page", first, err)
	}
	next := ReadRequest{Offset: *first.Next, Digest: first.Metadata.Digest}
	last, err := Page(s, next, nil)
	if err != nil || last.Next != nil || first.Patch+last.Patch != string(s.Patch) {
		t.Fatal("patch pages changed bytes", last, err)
	}
	changed := readState(strings.Repeat("b", PageBytes) + "é tail\n")
	checkInvalidPatchPages(t, changed, next, s)
	unicode := readState(strings.Repeat("a", PageBytes-1) + "é")
	got, err := Page(unicode, ReadRequest{}, nil)
	if err != nil || !utf8.ValidString(got.Patch) || len(got.Patch) != PageBytes-1 {
		t.Fatal("UTF-8 boundary damaged patch", err)
	}
	checkPatchBufferIntegrity(t, s)
}
func TestAssistPatchRefusesRunSecret(t *testing.T) {
	value := []byte("synthetic-run-value")
	for _, text := range []string{"diff --git a/" + string(value) + " b/file\n", "@@ hunk @@\n " + string(value) + "\n", strings.Repeat("x", PageBytes-5) + string(value) + "\n"} {
		s := readState(text)
		for _, q := range []ReadRequest{{}, {Offset: PageBytes, Digest: s.Metadata.Digest}} {
			got, err := Page(s, q, [][]byte{nil, {}, value})
			if err == nil || publicerr.Classify(err).Reason() != SecretReason || got.Patch != "" || len(got.Metadata.Files) > 0 || strings.Contains(err.Error(), string(value)) {
				t.Fatal("whole-buffer secret escaped", got, err)
			}
		}
	}
	s := readState("encoded or unrelated content\n")
	got, err := Page(s, ReadRequest{}, [][]byte{nil, {}, value})
	if err != nil || !bytes.Equal([]byte(got.Patch), s.Patch) {
		t.Fatal("empty or absent values blocked", err)
	}
}
func TestAssistMessageBounds(t *testing.T) {
	for _, err := range []error{Refuse("patch digest changed"), Refuse("patch page invalid"), Refuse("patch secret check unavailable"), Unavailable(), publicerr.New(publicerr.InvalidTransition, SecretReason, SecretRemedy, nil)} {
		p := publicerr.Classify(err)
		if len([]rune(p.Reason())) > 40 || len([]rune(p.Reason())) > 80 || len([]rune(p.Remedy())) > 120 || p.Reason() == "" || p.Remedy() == "" || strings.Contains(p.Reason()+p.Remedy(), "…") {
			t.Fatal("message bounds", p)
		}
	}
}

func checkInvalidPatchPages(t *testing.T, changed State, next ReadRequest, s State) {
	t.Helper()
	for _, q := range []ReadRequest{next, {Offset: 1}, {Digest: "bad"}, {Offset: -1}, {Offset: int64(len(s.Patch)) + 1}, {Limit: PageBytes + 1}, {Limit: -1}, {Offset: PageBytes + 1, Digest: s.Metadata.Digest}} {
		got, err := Page(changed, q, nil)
		if err == nil || got.Patch != "" || len(got.Metadata.Files) > 0 {
			t.Fatal("unbound page leaked", q, got, err)
		}
	}
}

func checkPatchBufferIntegrity(t *testing.T, s State) {
	t.Helper()
	corrupt := s
	corrupt.Patch = []byte("different")
	corrupt.Metadata.Size = int64(len(corrupt.Patch))
	if _, err := Page(corrupt, ReadRequest{}, nil); err == nil {
		t.Fatal("unverified memory served")
	}
	wrongSize := s
	wrongSize.Metadata.Size++
	if _, err := Page(wrongSize, ReadRequest{}, nil); err == nil {
		t.Fatal("wrong size served")
	}
	oversized := readState(strings.Repeat("x", MaxPatchBytes+1))
	if _, err := Page(oversized, ReadRequest{}, nil); err == nil {
		t.Fatal("oversized patch served")
	}

}
