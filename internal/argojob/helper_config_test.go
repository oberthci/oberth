package argojob

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMalformedHelperConfigurationNeverStartsOriginal(t *testing.T) {
	for _, test := range []struct{ key, value string }{
		{"ATTEMPT", "wrong"}, {"ATTEMPT", "-1"},
		{"LIMIT", "wrong"}, {"LIMIT", "-1"},
		{"TTL", "wrong"}, {"TTL", "-1"}, {"TTL", "0"}, {"TTL", "14401"},
		{"PROTOCOL", "1"},
	} {
		t.Run(test.key+test.value, func(t *testing.T) {
			r, _ := testHoldRuntime(t)
			original := r.env
			r.env = func(key string) string {
				if key == "OBERTH_HOLD_"+test.key {
					return test.value
				}
				return original(key)
			}
			marker := filepath.Join(r.root, "effect")
			code := r.dispatch(t.Context(), []string{"run", "--", "sh", "-c", "printf changed > \"$1\"", "sh", marker}, HoldIO{In: strings.NewReader(""), Out: io.Discard, Err: io.Discard})
			if code != 126 {
				t.Fatal("invalid configuration admitted", test, code)
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatal("invalid configuration started original", test, err)
			}
			if _, err := os.Stat(filepath.Join(r.root, "entry")); !os.IsNotExist(err) {
				t.Fatal("invalid configuration claimed entry", test, err)
			}
		})
	}
}
func TestSocketShapesCannotCreateHold(t *testing.T) {
	for kind, create := range map[string]func(string) error{
		"directory": func(path string) error { return os.Mkdir(path, 0700) },
		"symlink":   func(path string) error { return os.Symlink("missing", path) },
	} {
		t.Run(kind, func(t *testing.T) {
			r, _ := testHoldRuntime(t)
			path := filepath.Join(r.root, "hold.sock")
			if err := create(path); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			var diagnostic bytes.Buffer
			if code := r.dispatch(ctx, []string{"run", "--", "sh", "-c", "exit 7"}, HoldIO{In: strings.NewReader(""), Out: io.Discard, Err: &diagnostic}); code != 125 {
				t.Fatal("bind failure changed original code", code)
			}
			if ctx.Err() != nil || strings.Contains(diagnostic.String(), "held for a fix") {
				t.Fatal("occupied socket path created a hold", diagnostic.String())
			}
			if _, err := os.Lstat(path); err != nil {
				t.Fatal("occupied socket path was removed", err)
			}
			if _, err := os.Lstat(filepath.Join(r.root, "missing")); !os.IsNotExist(err) {
				t.Fatal("bind followed the socket symlink", err)
			}
		})
	}
}
