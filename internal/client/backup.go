package client

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"strings"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
)

// DatabaseBackup opens the independently authorized canonical database stream.
// The caller supplies its deadline, verifies the archive and closes the body.
func (c *Client) DatabaseBackup(ctx context.Context, maxBytes int64, withHistory bool) (io.ReadCloser, error) {
	args := apicontract.DatabaseBackupArgs{MaxDatabaseBytes: maxBytes, WithHistory: withHistory}
	body, _ := json.Marshal(args)
	address := strings.TrimSuffix(c.endpoint, "/mcp") + "/api/admin/database-backup"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(body))
	if err != nil {
		return nil, failure("url", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/octet-stream")
	response, err := c.authenticatedRequest(req)
	if err != nil {
		return nil, requestFailure(apicontract.Definition{}, err)
	}
	media, _, mediaErr := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if response.StatusCode == http.StatusOK && mediaErr == nil && media == "application/octet-stream" {
		return response.Body, nil
	}
	defer response.Body.Close()
	if response.StatusCode >= 400 && media == "application/json" {
		body, readErr := io.ReadAll(io.LimitReader(response.Body, apicontract.AdminBytes+1))
		if readErr == nil && len(body) <= apicontract.AdminBytes {
			return nil, DatabaseBackupRefusal(body, response.StatusCode, maxBytes)
		}
	}
	return nil, failure("reply", nil)
}

// DatabaseBackupRefusal decodes the same public refusal on both backup routes.
func DatabaseBackupRefusal(body []byte, status int, maxBytes int64) error {
	// The old strict endpoint accepts only an empty object. Only diagnose the
	// compatibility case when this request actually included a producer limit.
	var wire struct{ Code, Reason, Detail string }
	if status == http.StatusBadRequest && maxBytes != 0 && json.Unmarshal(body, &wire) == nil &&
		wire.Code == string(publicerr.InvalidInput) &&
		(wire.Reason == "Invalid request arguments." || wire.Reason == "A JSON field is unknown." && strings.HasPrefix(wire.Detail, `Unknown field "max_database_bytes";`)) {
		const recovery = "copy the stopped database volume, then upgrade with --no-backup"
		refusal := publicerr.New(publicerr.InvalidInput, "server too old for backup limit", recovery, nil)
		refusal.ID = "backup-limit-unsupported"
		refusal.Detail = recovery
		return refusal
	}
	return resultError(body)
}
