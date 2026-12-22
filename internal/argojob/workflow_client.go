package argojob

import (
	"context"
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	scheme "github.com/argoproj/argo-workflows/v4/pkg/client/clientset/versioned/scheme"
	typed "github.com/argoproj/argo-workflows/v4/pkg/client/clientset/versioned/typed/workflow/v1alpha1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/rest"
)

// WorkflowClient adapts a namespace-scoped native client to the execution port.
type WorkflowClient struct {
	Client    typed.ArgoprojV1alpha1Interface
	Namespace string
}

// Create disables client-go retries only for the Workflow POST. Other
// operations retain the generated client's behavior.
func (c WorkflowClient) Create(ctx context.Context, w *wf.Workflow, opts meta.CreateOptions) (*wf.Workflow, error) {
	client := c.Client.RESTClient()
	if native, ok := client.(*rest.RESTClient); client == nil || ok && native == nil {
		// Generated in-memory clientsets return a typed nil RESTClient.
		return c.Client.Workflows(c.Namespace).Create(ctx, w, opts)
	}
	result := &wf.Workflow{}
	err := client.Post().Namespace(c.Namespace).Resource("workflows").VersionedParams(&opts, scheme.ParameterCodec).Body(w).MaxRetries(0).Do(ctx).Into(result)
	return result, err
}

func (c WorkflowClient) Get(ctx context.Context, name string, opts meta.GetOptions) (*wf.Workflow, error) {
	return c.Client.Workflows(c.Namespace).Get(ctx, name, opts)
}

func (c WorkflowClient) Patch(ctx context.Context, r PatchRequest) (*wf.Workflow, error) {
	return c.Client.Workflows(c.Namespace).Patch(ctx, r.Name, types.JSONPatchType, r.Body, meta.PatchOptions{})
}
