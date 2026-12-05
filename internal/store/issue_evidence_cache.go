package store

import (
	"context"
	"database/sql"
	"maps"
	"slices"
	"sync"
)

// Repository evidence is immutable and independent of scope and issue floors.
// Keep the passed promotion graph with its dates: a later write rereads only
// changed promotions, while publication receipts still prove exact delivery.
type repositoryEvidence struct {
	head       int64
	repos      map[string]map[string]deliveryDate
	promotions map[string]*deliveryPromotion
}
type issueEvidence struct {
	mu    sync.Mutex
	value *repositoryEvidence
}

func (s *Store) snapshotEvidence(ctx context.Context, tx *sql.Tx, repos []string) (map[string]map[string]deliveryDate, error) {
	if len(repos) == 0 {
		return nil, nil
	}
	var head int64
	if err := tx.QueryRowContext(ctx, `SELECT id FROM audit_head WHERE singleton=1`).Scan(&head); err != nil {
		return nil, err
	}
	c := &s.issueEvidence
	c.mu.Lock()
	previous := c.value
	c.mu.Unlock()
	if previous == nil || previous.head > head {
		previous = &repositoryEvidence{}
	}
	changed, ids, err := evidenceChanges(ctx, tx, previous.head, head)
	if err != nil {
		return nil, err
	}
	missing := []string{}
	for _, repo := range repos {
		if previous.repos[repo] == nil {
			missing = append(missing, repo)
		}
	}
	next := &repositoryEvidence{head: head, repos: previous.repos, promotions: previous.promotions}
	if changed || len(missing) > 0 {
		next, err = refreshEvidence(ctx, tx, previous, evidenceRefresh{head: head, missing: missing, changed: ids})
		if err != nil {
			return nil, err
		}
	}
	c.publish(previous, next)
	return next.repos, nil
}

func (c *issueEvidence) publish(previous, next *repositoryEvidence) {
	c.mu.Lock()
	if c.value == nil || c.value.head <= next.head {
		if c.value != nil && c.value.head == next.head && c.value != previous {
			next.repos = maps.Clone(next.repos)
			next.promotions = maps.Clone(next.promotions)
			for repo, dates := range c.value.repos {
				if next.repos[repo] == nil {
					next.repos[repo] = dates
				}
			}
			for id, p := range c.value.promotions {
				if next.promotions[id] == nil {
					next.promotions[id] = p
				}
			}
		}
		c.value = next
	}
	c.mu.Unlock()
}

// Inspect only audit rows since this cache's snapshot. Non-evidence writes
// advance its witness without dropping any repository facts.
func evidenceChanges(ctx context.Context, tx *sql.Tx, before, after int64) (bool, []string, error) {
	if before == 0 || before == after {
		return false, nil, nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT resource_type,resource_id FROM audit WHERE id>? AND id<=? AND resource_type IN ('promotion','publication')`, before, after)
	if err != nil {
		return false, nil, err
	}
	defer func() { _ = rows.Close() }()
	changed := false
	ids := []string{}
	for rows.Next() {
		var kind, id string
		if err = rows.Scan(&kind, &id); err != nil {
			return false, nil, err
		}
		changed = true
		if kind == "promotion" {
			ids = append(ids, id)
		}
	}
	return changed, ids, rows.Err()
}

type evidenceRefresh struct {
	head             int64
	missing, changed []string
}

func refreshEvidence(ctx context.Context, tx *sql.Tx, previous *repositoryEvidence, change evidenceRefresh) (*repositoryEvidence, error) {
	repos := slices.Clone(change.missing)
	for repo := range previous.repos {
		repos = append(repos, repo)
	}
	promotions := map[string]*deliveryPromotion{}
	for id, p := range previous.promotions {
		copy := *p
		copy.landed = false
		promotions[id] = &copy
	}
	for _, id := range change.changed {
		delete(promotions, id)
	}
	if len(change.missing) > 0 {
		rows, err := deliveryPromotions(ctx, tx, change.missing, nil)
		if err != nil {
			return nil, err
		}
		maps.Copy(promotions, rows)
	}
	if len(change.changed) > 0 {
		rows, err := deliveryPromotions(ctx, tx, repos, change.changed)
		if err != nil {
			return nil, err
		}
		maps.Copy(promotions, rows)
	}
	released, err := deliveryPublications(ctx, tx, repos, promotions)
	if err != nil {
		return nil, err
	}
	dates := map[string]map[string]deliveryDate{}
	for _, repo := range repos {
		dates[repo] = map[string]deliveryDate{}
	}
	for key, d := range deliveryDates(promotions, released) {
		dates[key[0]][key[1]] = d
	}
	return &repositoryEvidence{head: change.head, repos: dates, promotions: promotions}, nil
}
