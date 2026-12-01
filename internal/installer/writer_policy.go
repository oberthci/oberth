package installer

import (
	"context"

	"github.com/oberthci/oberth/internal/secretstore"
	"golang.org/x/mod/semver"
)

func (p *Plan) needsWriterPolicy(source string) bool {
	return settingText(p.request.Values, "secretStore", "bundled") == "on" && semver.IsValid(source) && semver.Compare(source, "v0.30.21") <= 0
}

func (m Maintenance) reviewWriterUpgrade(ctx context.Context, p *UpgradePlan) (*UpgradePlan, error) {
	if err := m.Engine.reviewWriterPolicy(ctx, p.Plan, p.record.Source.Version); err != nil {
		p.Plan.Close()
		return nil, err
	}
	p.Plan.review = append(p.Plan.review, m.Engine.reviewBackup(ctx, p.Plan)...)
	p.Plan.rehash()
	return p, nil
}

func (e *Engine) reviewWriterPolicy(ctx context.Context, p *Plan, source string) error {
	if !p.needsWriterPolicy(source) {
		return nil
	}
	receipt := e.Credentials.pathFor("writer-policy-setup.json")
	if err := secretstore.CheckBackupAuthorization(receipt); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, storeProbe)
	defer cancel()
	client, closeStore, err := e.storeClient(ctx, storeSettings(p))
	if err == nil {
		defer closeStore()
		defer client.Close()
		if err = client.CheckBackupGeneration(ctx, receipt); err != nil {
			return err
		}
	}
	p.review = append(p.review, "Store writer policy: update exact v0.30.0 to v0.30.21 policy for presence checks; other drift refuses. Saved unseal share authorizes it; issued root access is revoked.")
	return nil
}

func (e *Engine) upgradeWriterPolicy(ctx context.Context, p *Plan, source string) error {
	if !p.needsWriterPolicy(source) {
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
