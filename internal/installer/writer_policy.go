package installer

import "context"

func (m Maintenance) reviewWriterUpgrade(ctx context.Context, p *UpgradePlan) (*UpgradePlan, error) {
	p.Plan.review = append(p.Plan.review, m.Engine.reviewBackup(ctx, p.Plan)...)
	p.Plan.rehash()
	return p, nil
}
