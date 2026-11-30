package installer_test

import (
	"os"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	authv1 "k8s.io/api/authorization/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
)

// This read-only integration test checks the actual API server's authorization
// after installing this release. The kubeconfig must allow SubjectAccessReview.
func TestAssistExecAuthorization(t *testing.T) {
	path := os.Getenv("OBERTH_TEST_ASSIST_RBAC_KUBECONFIG")
	if path == "" {
		t.Skip("requires an installed release and OBERTH_TEST_ASSIST_RBAC_KUBECONFIG")
	}
	server := os.Getenv("OBERTH_TEST_ASSIST_RBAC_SERVER_NAMESPACE")
	runs := os.Getenv("OBERTH_TEST_ASSIST_RBAC_RUNS_NAMESPACE")
	if server == "" || runs == "" || server == runs {
		t.Fatal("set distinct OBERTH_TEST_ASSIST_RBAC_{SERVER,RUNS}_NAMESPACE")
	}
	config, err := clientcmd.BuildConfigFromFlags("", path)
	if err != nil {
		t.Fatal(err)
	}
	client, err := kubernetes.NewForConfig(config)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		identity, namespace, verb string
		want                      bool
	}{
		{"system:serviceaccount:" + server + ":oberth", runs, "create", admissioncontract.AssistEnabled},
		{"system:serviceaccount:" + server + ":oberth", runs, "get", false},
		{"system:serviceaccount:" + server + ":oberth", server, "create", false},
		{"system:serviceaccount:" + server + ":oberth", "default", "create", false},
		{"system:serviceaccount:" + server + ":oberth", "kube-system", "create", false},
		{"system:serviceaccount:" + server + ":oberth-controller", runs, "create", true},
		{"system:serviceaccount:" + server + ":oberth-controller", runs, "get", false},
		{"system:serviceaccount:" + server + ":oberth-controller", server, "create", false},
		{"system:serviceaccount:" + server + ":default", runs, "create", false},
		{"system:serviceaccount:" + runs + ":oberth", runs, "create", false},
		{"system:serviceaccount:" + runs + ":default", runs, "create", false},
		{"system:serviceaccount:" + runs + ":pipeline", runs, "create", false},
		{"ordinary-user", runs, "create", false},
	} {
		t.Run(tc.identity+"/"+tc.namespace+"/"+tc.verb, func(t *testing.T) {
			review := &authv1.SubjectAccessReview{Spec: authv1.SubjectAccessReviewSpec{
				User: tc.identity, Groups: assistIdentityGroups(tc.identity),
				ResourceAttributes: &authv1.ResourceAttributes{Namespace: tc.namespace, Verb: tc.verb, Resource: "pods", Subresource: "exec"},
			}}
			result, err := client.AuthorizationV1().SubjectAccessReviews().Create(t.Context(), review, metav1.CreateOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if result.Status.EvaluationError != "" || result.Status.Allowed != tc.want {
				t.Fatalf("exec allowed=%t, want %t; evaluation=%s", result.Status.Allowed, tc.want, result.Status.EvaluationError)
			}
		})
	}
}

func assistIdentityGroups(identity string) []string {
	groups := []string{"system:authenticated"}
	if parts := strings.Split(identity, ":"); len(parts) == 4 && parts[0] == "system" && parts[1] == "serviceaccount" {
		groups = append(groups, "system:serviceaccounts", "system:serviceaccounts:"+parts[2])
	}
	return groups
}
