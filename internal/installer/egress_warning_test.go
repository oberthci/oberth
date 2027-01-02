package installer_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestEgressReviewWarnsForProtectedNamespaces(t *testing.T) {
	for _, namespace := range []string{"default", "kube-system", "kube-public", "kube-node-lease", "kube-custom", "frontdoor", "jobs", "deploy"} {
		t.Run(namespace, func(t *testing.T) {
			f := setup(t)
			f.choices.Namespace, f.choices.PipelineNamespace = "frontdoor", "jobs"
			allow := []any{map[string]any{"namespace": namespace, "port": 22, "protocol": "TCP"}}
			f.choices.Values = map[string]any{"policies": map[string]any{"allow": allow}}
			plan := prepare(t, f)
			review := strings.Join(plan.Review(), "\n")
			if !strings.Contains(review, fmt.Sprintf("Egress allow: namespace %s TCP/22", namespace)) {
				t.Fatal(review)
			}
			warned := strings.Contains(review, "WARNING: protected namespace")
			if warned != (namespace != "deploy") {
				t.Fatal("incorrect namespace warning", review)
			}
			if warned && (!strings.Contains(review, "every run") || !strings.Contains(review, "Resource capability restrictions do not block network access")) {
				t.Fatal(review)
			}
			var detail struct {
				Values map[string]any `json:"values"`
			}
			if err := json.Unmarshal([]byte(strings.Join(plan.Detail(), "\n")), &detail); err != nil {
				t.Fatal(err)
			}
			raw, _ := json.Marshal(allow)
			got, _ := json.Marshal(detail.Values["policies"].(map[string]any)["allow"])
			if string(got) != string(raw) {
				t.Fatal("warning changed allowance", detail)
			}
		})
	}
}
