package assistpatch

import (
	"bytes"
	"strconv"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestBinarySubmissionDecodedWorkBudgets(t *testing.T) {
	for _, tc := range []struct {
		name   string
		sizes  map[string][]submissionSize
		refuse bool
	}{
		{"separate directions", map[string][]submissionSize{"a": {
			{before: 4 << 20, after: 3 << 20, binary: true},
			{before: 3 << 20, after: 4 << 20, binary: true},
		}}, false},
		{"decoded replacement", map[string][]submissionSize{"a": {
			{before: 1 << 20, after: 1 << 20, decodedAfter: 4 << 20, binary: true},
			{before: 1 << 20, after: 1 << 20, decodedAfter: 4 << 20, binary: true},
		}}, true},
		{"decoded preimage", map[string][]submissionSize{"a": {
			{before: 1 << 20, after: 1 << 20, decodedBefore: 4 << 20, binary: true},
			{before: 1 << 20, after: 1 << 20, decodedBefore: 4 << 20, binary: true},
		}}, true},
		{"mixed text", map[string][]submissionSize{
			"a": {{after: 3 << 20, binary: true}, {after: 3 << 20, binary: true}},
			"b": {{after: 2 << 20}},
		}, true},
		{"sequential text", map[string][]submissionSize{"a": {
			{before: 4 << 20, after: 4 << 20},
			{before: 4 << 20, after: 4 << 20},
		}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := checkSubmittedSizes(tc.sizes)
			if tc.refuse {
				if err == nil || publicerr.Classify(err).Reason() != TotalBoundsReason {
					t.Fatal("decoded work omitted from aggregate", err)
				}
			} else if err != nil {
				t.Fatal("existing budget semantics changed", err)
			}
		})
	}
}

func TestRepeatedBinarySubmissionRecords(t *testing.T) {
	for _, producer := range []string{"literal", "delta"} {
		t.Run(producer, func(t *testing.T) {
			before := File{Data: bytes.Repeat([]byte("\x00fixture data\n"), 5000)}
			after := File{Data: bytes.Clone(before.Data)}
			copy(after.Data[3000:], "changed")
			base := map[string]File{"fixture.gz": before}
			forward := submissionRecordPatch(t, producer, before, after)
			reverse := submissionRecordPatch(t, producer, after, before)
			patch := strings.Repeat(forward+reverse, 3)
			s, err := ParseSubmission(t.Context(), patch)
			if err != nil {
				t.Fatal(err)
			}
			checkSubmissionRecordSizes(t, s)
			c, err := s.Capture(t.Context(), base, nil)
			if err != nil || !bytes.Equal(c.Changes["fixture.gz"].File.Data, before.Data) {
				t.Fatal("sequential binary patch changed", err)
			}
		})
	}
}

func submissionRecordPatch(t *testing.T, producer string, before, after File) string {
	t.Helper()
	var patch []byte
	if producer == "delta" {
		patch = gitBinaryPatch(t, "fixture.gz", before, after)
	} else {
		var err error
		patch, err = Diff(map[string]File{"fixture.gz": before}, map[string]File{"fixture.gz": after})
		if err != nil {
			t.Fatal(err)
		}
	}
	if !bytes.Contains(patch, []byte("\n"+producer+" ")) {
		t.Fatal("fixture lacks expected binary record")
	}
	return string(patch)
}

func checkSubmissionRecordSizes(t *testing.T, s Submission) {
	t.Helper()
	records := s.sizes["fixture.gz"]
	if len(records) != 6 || len(s.Paths) != 1 {
		t.Fatal("repeated path records lost", len(records), s.Paths)
	}
	var decoded []int
	for line := range strings.SplitSeq(s.patch, "\n") {
		if strings.HasPrefix(line, "literal ") || strings.HasPrefix(line, "delta ") {
			_, n, _ := strings.Cut(line, " ")
			size, err := strconv.Atoi(n)
			if err != nil {
				t.Fatal(err)
			}
			decoded = append(decoded, size)
		}
	}
	if len(decoded) != 2*len(records) {
		t.Fatal("fixture lacks forward/reverse records", len(decoded))
	}
	for i, size := range records {
		if size.decodedAfter != decoded[2*i] || size.decodedBefore != decoded[2*i+1] {
			t.Fatal("decoded binary record sizes lost", i, size)
		}
	}
}
