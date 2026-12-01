package secretstore_test

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/secretstore"
	"github.com/oberthci/oberth/internal/secretstore/fake"
)

func TestWriterPresencePolicyExcludesAccountIndex(t *testing.T) {
	backend := &fake.Store{}
	client, err := secretstore.New(secretstore.Connection{URL: "https://store.oberth.svc", Transport: backend})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err = client.Setup(t.Context(), []byte("operator"), config()); err != nil {
		t.Fatal(err)
	}
	policy := backend.Resources["/sys/policies/acl/oberth-writer"]["policy"].(string)
	patterns := listPolicyPatterns(t, policy)
	allowed := func(path string) bool {
		for _, pattern := range patterns {
			if pattern.MatchString(path) {
				return true
			}
		}
		return false
	}
	for _, path := range []string{"oberth/", "oberth/steps", "oberth/steps/", "oberth/step/", "oberth/steps-prefix/", "oberth/steps//", "other/steps/step-one/", "auth/token/"} {
		if allowed(path) {
			t.Fatalf("writer LIST includes unnecessary path %q", path)
		}
	}
	writer := secretstore.Writer{Client: client, Config: config(), Token: func(context.Context) ([]byte, error) { return []byte("projection"), nil }}
	checkPresencePolicyRequests(t, writer, backend, allowed)
}

func checkPresencePolicyRequests(t *testing.T, writer secretstore.Writer, backend *fake.Store, allowed func(string) bool) {
	t.Helper()
	for _, secret := range []string{"key", "registry/key", "registry/nested/key"} {
		backend.Calls = nil
		if _, err := writer.Present(t.Context(), "step-one", secret); err != nil {
			t.Fatal(err)
		}
		listed := false
		for _, call := range backend.Calls {
			if call.Method == "LIST" {
				listed = true
				if !allowed(strings.TrimPrefix(call.Path, "/")) {
					t.Fatalf("writer LIST excludes required containing directory %q", call.Path)
				}
			}
		}
		if !listed {
			t.Fatal("presence did not list its containing directory")
		}
	}
}

// The exact authority contract pins the policy grammar to path rules with a
// single-segment + and terminal prefix *. Match those against real LIST paths.
func listPolicyPatterns(t *testing.T, policy string) []*regexp.Regexp {
	t.Helper()
	var patterns []*regexp.Regexp
	for _, rule := range regexp.MustCompile(`path "([^"]+)" \{ capabilities = \[([^]]+)\] \}`).FindAllStringSubmatch(policy, -1) {
		if strings.Contains(rule[2], `"list"`) {
			expression := strings.ReplaceAll(regexp.QuoteMeta(rule[1]), `\+`, `[^/]+`)
			expression = strings.ReplaceAll(expression, `\*`, `.*`)
			patterns = append(patterns, regexp.MustCompile("^"+expression+"$"))
		}
	}
	if len(patterns) == 0 {
		t.Fatal("writer policy has no LIST authority")
	}
	return patterns
}
