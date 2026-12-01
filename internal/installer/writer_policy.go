package installer

import (
	"context"

	"github.com/oberthci/oberth/internal/secretstore"
)

func (p *Plan) reviewWriterPolicy() {
	if settingText(p.request.Values, "secretStore", "bundled") == "on" {
		p.review = append(p.review, "Store writer policy: update exact v0.30.21 policy for presence checks; other drift refuses. Saved unseal share authorizes it; issued root access is revoked.")
	}
}

func (e *Engine) upgradeWriterPolicy(ctx context.Context, p *Plan) error {
	if settingText(p.request.Values, "secretStore", "bundled") != "on" {
		return nil
	}
	share, err := e.Credentials.read("recovery")
	if err != nil {
		return described("unseal-key", err, e.Credentials.pathFor("recovery"))
	}
	defer clear(share)
	cfg := storeSettings(p)
	client, close, err := e.storeClient(ctx, cfg)
	if err != nil {
		return err
	}
	defer close()
	defer client.Close()
	return client.UpgradeWriterPolicy(ctx, secretstore.BackupAuthorization{Config: cfg, Share: share, Receipt: e.Credentials.pathFor("writer-policy-setup.json")})
}
