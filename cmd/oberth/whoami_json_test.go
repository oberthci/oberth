package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWhoamiMalformedJSONHasFixedRefusal(t *testing.T) {
	for _, mode := range whoamiModes() {
		a, _, _, private := whoamiFixture(t)
		path := filepath.Join(a.base, "joined", "installation.json")
		var want string
		for _, raw := range [][]byte{
			private, []byte(`null`), []byte(`[]`), []byte(`{`),
			[]byte(`{"server_url":"https://oberth.invalid"} trailing`),
			[]byte(`{"server_url":123}`), []byte(`{"server_url":"https://oberth.invalid","identity":{}}`),
			[]byte(`{"server_url":"https://oberth.invalid","scope":"secret-value"}`),
			append([]byte(`{"server_url":"https://oberth.invalid","identity":"`), 0xff, '"', '}'),
			bytes.Repeat([]byte("x"), (1<<20)+1),
		} {
			if err := os.WriteFile(path, raw, 0600); err != nil {
				t.Fatal(err)
			}
			got := checkWhoamiAliasRefusal(t, a, append([]string{"whoami"}, mode...), private)
			if want != "" && got != want {
				t.Fatal("parse failure changed the fixed diagnostic")
			}
			want = got
			if strings.Contains(got, "secret-value") {
				t.Fatal("parse error echoed file bytes")
			}
		}
	}
}

func TestWhoamiLegacyMetadataAndMissingRepository(t *testing.T) {
	a, out, diagnostic, _ := whoamiFixture(t)
	path := filepath.Join(a.base, "joined", "installation.json")
	// Installer records contain other public fields which are not displayed.
	raw := []byte(`{"server_url":"https://oberth.invalid","version":1,"context":"hidden-value"}`)
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	a.git = func(context.Context, []string) (string, error) { return "", errors.New("private Git diagnostic") }
	if code := a.run(t.Context(), []string{"whoami", "--json"}); code != 0 || diagnostic.Len() != 0 {
		t.Fatal("legacy profile failed", code)
	}
	for _, fragment := range []string{`"identity":""`, `"scope":null`, `"repository":""`} {
		if !strings.Contains(out.String(), fragment) {
			t.Fatal("unsaved metadata was inferred")
		}
	}
	if strings.Contains(out.String(), "hidden-value") {
		t.Fatal("unknown metadata was echoed")
	}
}
