package secretstore

import (
	"context"
	"fmt"
	"net/http"
)

const writerPolicyV03021 = `path "%s/steps/*" { capabilities = ["create", "update", "delete"] }
path "auth/token/revoke-self" { capabilities = ["update"] }`

// UpgradeWriterPolicy replaces only the exact v0.30.0 to v0.30.21 writer policy. Setup and
// Check remain strict; quorum authority is journaled and revoked on every outcome.
func (c *Client) UpgradeWriterPolicy(ctx context.Context, request BackupAuthorization) error {
	if err := request.Config.Validate(); err != nil {
		return err
	}
	return c.withUnseal(ctx, request.Share, request.Receipt, func(token []byte) error {
		return c.upgradeWriterPolicy(ctx, token, request.Config)
	})
}

func (c *Client) upgradeWriterPolicy(ctx context.Context, token []byte, cfg Config) error {
	want := cfg.writerPolicy()
	var live response
	_, err := c.JSON(ctx, Request{Method: "GET", Path: want.Path, Token: token, Accept: http.StatusNotFound}, &live)
	if err != nil {
		return err
	}
	if live.Data["policy"] == want.Value["policy"] {
		return nil
	}
	if live.Data["policy"] != fmt.Sprintf(writerPolicyV03021, cfg.Mount) {
		return refuse("drift", nil)
	}
	if err = c.apply(ctx, token, []Change{want}); err != nil {
		return err
	}
	plan, err := c.Plan(ctx, token, []Change{want})
	if err == nil && len(plan) != 0 {
		return refuse("drift", nil)
	}
	return err
}
