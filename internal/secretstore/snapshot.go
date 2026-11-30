package secretstore

import (
	"context"
	"fmt"
	"io"
	"net/http"
)

// BackupRole is bound only to the installation's dedicated backup account.
const BackupRole = "oberth-backup"

type SnapshotRequest struct {
	Config Config
	JWT    []byte
	Limit  int64
}

// SnapshotAvailable checks snapshot read access without requiring root authority.
// Existing stores may not have the backup role yet. Other failures remain errors.
func (c *Client) SnapshotAvailable(ctx context.Context, request SnapshotRequest) (bool, error) {
	if len(request.JWT) == 0 || len(request.JWT) > 64<<10 || !validName(request.Config.AuthMount) {
		return false, refuse("input", nil)
	}
	var result struct {
		Auth struct {
			Token string `json:"client_token"`
		} `json:"auth"`
	}
	status, err := c.JSON(ctx, Request{Method: "POST", Path: "/auth/" + request.Config.AuthMount + "/login", Body: map[string]string{"jwt": string(request.JWT), "role": BackupRole}}, &result)
	if status == http.StatusBadRequest || status == http.StatusForbidden || status == http.StatusNotFound {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if result.Auth.Token == "" {
		return false, refuse("response", nil)
	}
	token := []byte(result.Auth.Token)
	defer clear(token)
	available, err := c.snapshotReadable(ctx, token)
	return available, joinRevoke(ctx, c, token, err)
}

func (c *Client) snapshotReadable(ctx context.Context, token []byte) (bool, error) {
	// A permitted GET forces one server-side Raft snapshot. capabilities-self
	// needs an extra ACL right absent from the existing scoped backup policy.
	response, err := c.openSnapshot(ctx, token, c.http)
	if err != nil {
		return false, err
	}
	defer response.Body.Close()
	// Consume without retaining bytes so HTTP/TLS and the port-forward stream
	// close normally. The request deadline also bounds this discard.
	if _, err := io.Copy(io.Discard, response.Body); err != nil {
		return false, refuse("connect", ctxCause(ctx, err))
	}
	switch response.StatusCode {
	case http.StatusOK:
		return true, nil
	case http.StatusForbidden, http.StatusNotFound:
		return false, nil
	default:
		return false, refuse("request", fmt.Errorf("HTTP %d", response.StatusCode))
	}
}

// Snapshot streams the native Raft snapshot under a short-lived read-only login.
// The caller owns the total deadline and encrypts the output as it arrives.
func (c *Client) Snapshot(ctx context.Context, request SnapshotRequest, out io.Writer) (err error) {
	cfg, jwt, limit := request.Config, request.JWT, request.Limit
	if out == nil || limit <= 0 {
		return refuse("input", nil)
	}
	token, err := c.login(ctx, jwt, cfg.AuthMount, BackupRole)
	if err != nil {
		return err
	}
	defer clear(token)
	defer func() { err = joinRevoke(ctx, c, token, err) }()
	client := *c.http
	client.Timeout = 0 // The backup operation supplies its bounded lifetime.
	response, err := c.openSnapshot(ctx, token, &client)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return refuse("request", fmt.Errorf("HTTP %d", response.StatusCode))
	}
	n, err := io.Copy(out, io.LimitReader(response.Body, limit+1))
	if err != nil || n == 0 || n > limit {
		return refuse("limit", nil)
	}
	return nil
}

func (c *Client) openSnapshot(ctx context.Context, token []byte, client *http.Client) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.address+"/v1/sys/storage/raft/snapshot", nil)
	if err != nil {
		return nil, refuse("address", nil)
	}
	req.Header.Set("X-Vault-Token", string(token))
	response, err := client.Do(req)
	if err != nil {
		return nil, refuse("connect", ctx.Err())
	}
	return response, nil
}
