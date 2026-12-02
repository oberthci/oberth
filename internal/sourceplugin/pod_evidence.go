package sourceplugin

import (
	"context"
	"io"
	"net/http"
	"strings"

	"github.com/oberthci/oberth/internal/sourcedelivery"
)

// RegisterPod completes only after the server has durably retained this Pod's
// verified identity. It uses the same TLS, bound token and retry budget as load.
func (c *Client) RegisterPod(ctx context.Context) error {
	client := *c
	client.endpoint = strings.TrimSuffix(c.endpoint, sourcedelivery.LoadPath) + sourcedelivery.PodEvidencePath
	response, err := client.response(ctx, "")
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusNoContent {
		return failure(reasonTransfer)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 1))
	if err != nil || len(body) != 0 {
		return failure(reasonReceipt)
	}
	return nil
}
