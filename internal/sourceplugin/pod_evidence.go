package sourceplugin

import (
	"context"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/assistpatch"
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
	return saveHoldTiming(sourcecontract.HoldTimingDirectory, response)
}

func saveHoldTiming(root string, response *http.Response) error {
	if os.Getenv("OBERTH_ASSIST_STATE") != "1" {
		return nil
	}
	for header, name := range map[string]string{sourcedelivery.PodDeadlineHeader: assistpatch.HoldDeadlineFile, sourcedelivery.PodStartTimeHeader: assistpatch.HoldStartFile} {
		raw := response.Header.Get(header)
		if raw == "" {
			continue
		}
		if value, err := time.Parse(time.RFC3339Nano, raw); err != nil || value.IsZero() {
			return failure(reasonReceipt)
		}
		if err := writeHoldState(root, name, []byte(raw)); err != nil {
			return failure(reasonFile)
		}
	}
	return nil
}
