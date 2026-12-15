package assistpatch

import (
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestBinarySecretCheckOnlyDisclosedBodies(t *testing.T) {
	for _, mode := range []string{"original", "replacement", "text original", "text replacement", "mode only", "unrelated"} {
		t.Run(mode, func(t *testing.T) { checkDisclosedBinarySecret(t, mode) })
	}
}

func checkDisclosedBinarySecret(t *testing.T, mode string) {
	t.Helper()
	before := File{Data: []byte("\x00invented credential")}
	after := File{Data: []byte("\x00safe repair")}
	if mode == "replacement" {
		before, after = after, before
	}
	if mode == "text original" {
		before.Data = []byte("invented credential")
	}
	if mode == "text replacement" {
		after.Data = []byte("invented credential")
	}
	if mode == "mode only" {
		after = File{Data: before.Data, Exec: true}
	}
	base, overlay := map[string]File{"a": before}, map[string]File{"a": after}
	if mode == "unrelated" {
		overlay = map[string]File{"b": {Data: []byte("\x00safe repair")}}
	}
	patch, err := Diff(base, overlay)
	if err != nil {
		t.Fatal(err)
	}
	state := readState(string(patch))
	state.Base, state.Overlay = base, overlay
	got, err := Page(state, ReadRequest{Limit: 1}, [][]byte{[]byte("invented credential")})
	checkBinarySecretRead(t, got, err, mode != "mode only" && mode != "unrelated")
}

func checkBinarySecretRead(t *testing.T, got PageResult, err error, blocked bool) {
	t.Helper()
	if blocked {
		if err == nil || publicerr.Classify(err).Reason() != SecretReason || got.Patch != "" || len(got.Metadata.Files) != 0 {
			t.Fatal("binary bytes bypassed export check", err)
		}
	} else if err != nil {
		t.Fatal("undisclosed body blocked export", err)
	}
}
