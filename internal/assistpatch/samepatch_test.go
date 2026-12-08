package assistpatch

import (
	"bytes"
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestFoldAlreadyAcceptedChange(t *testing.T) {
	for name, file := range map[string]File{
		"content": {Data: []byte("fixed\n")},
		"delete":  {Deleted: true},
		"mode":    {Data: []byte("base\n"), Exec: true},
		"add":     {Data: []byte("new\n")},
	} {
		t.Run(name, func(t *testing.T) {
			base := map[string]File{"f": {Data: []byte("base\n")}}
			if name == "add" {
				base["f"] = File{Deleted: true}
			}
			capture := Capture{Changes: map[string]Change{"f": {Before: base["f"].Stamp(), File: file}}}
			first, err := Empty().Fold(1, capture, base, nil)
			if err != nil {
				t.Fatal(err)
			}
			second, err := first.Fold(2, capture, base, nil)
			if err != nil {
				t.Fatal("identical sibling fix refused", err)
			}
			want := first.Metadata
			want.Version = 2
			if !bytes.Equal(second.Patch, first.Patch) || len(second.Overlay) != 1 || !reflect.DeepEqual(second.Metadata, want) || second.Chain != foldChain(first.Chain, 2, first.Metadata.Digest) {
				t.Fatal("identical fix changed patch or lost cycle binding", second)
			}
			// Equality must not authorize a dirty, undelivered preimage.
			capture.Changes["f"] = Change{Before: File{Data: []byte("dirty\n")}.Stamp(), File: file}
			if _, err := first.Fold(2, capture, base, nil); err == nil || publicerr.Classify(err).Reason() != "patch preimage changed" {
				t.Fatal("identical result bypassed preimage validation", err)
			}
		})
	}
}

func TestFoldConflictingChange(t *testing.T) {
	base := map[string]File{"f": {Data: []byte("base\n")}}
	fixed := File{Data: []byte("fixed\n")}
	first, err := Empty().Fold(1, Capture{Changes: map[string]Change{"f": {Before: base["f"].Stamp(), File: fixed}}}, base, nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, file := range map[string]File{
		"content": {Data: []byte("different\n")},
		"mode":    {Data: fixed.Data, Exec: true},
		"delete":  {Deleted: true},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := first.Fold(2, Capture{Changes: map[string]Change{"f": {Before: base["f"].Stamp(), File: file}}}, base, nil)
			if err == nil || publicerr.Classify(err).Reason() != "patch conflicts with earlier fix" || publicerr.Classify(err).Remedy() != "Push your reviewed patch for a fresh run." {
				t.Fatal("conflict lost refusal or remedy", err)
			}
			if first.Overlay["f"].Stamp() != fixed.Stamp() {
				t.Fatal("conflict changed accepted overlay")
			}
		})
	}
}
