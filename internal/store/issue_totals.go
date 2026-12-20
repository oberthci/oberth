package store

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// issueFact is what list totals read from one issue revision. Work status and
// kind keep only JSON strings; delivery timestamps use database precision.
type issueFact struct {
	id, revision                int64
	upstream, repo, state       string
	workStatus, kind            string
	priority                    model.IssuePriority
	branch, delivery, updatedAt string
	closedAt                    string
	releasedIn                  string
	milestones                  []int64
	updated, floor              sql.NullFloat64
	malformed                   bool
	labels                      []string
	labelsKnown                 bool
}

// issueFacts is an in-process cache of every issue's facts, ordered by ID; it
// is never persisted. Writers replace facts under mu as they commit, and a
// reader pins its snapshot under mu, so the copy it takes matches that
// snapshot for every write of this process. Each snapshot's audit head and
// issue IDs and revisions are compared with the cache to catch writes of
// other processes: every audited write moves the head, and every unaudited
// issue write adds an ID or a revision.
type issueFacts struct {
	mu         sync.Mutex
	facts      []issueFact // immutable once stored; nil when unknown
	audit      int64       // the audit head the facts were read at or kept to
	generation uint64
}

const issueFactColumns = `SELECT id, revision, upstream, repo, state, priority, ok,
 CASE WHEN ok THEN json_extract(value,'$.work_status') END,
 CASE WHEN ok THEN json_extract(value,'$.kind') END,
 CASE WHEN ok THEN julianday(json_extract(value,'$.updated_at')) END,
 CASE WHEN ok THEN json_extract(value,'$.branch') END,
 CASE WHEN ok THEN json_extract(value,'$.updated_at') END,
 CASE WHEN ok THEN max(julianday(json_extract(value,'$.created_at')),coalesce(julianday(json_extract(value,'$.reopened_at')),0)) END,
 CASE WHEN ok THEN json_extract(value,'$.released_in') END,
 ` + issueMembershipJSON + `,
 CASE WHEN ok THEN coalesce(json_extract(value,'$.labels'),'[]') END,
 CASE WHEN ok THEN json_extract(value,'$.closed_at') END
FROM (SELECT id, revision, upstream, repo, state, priority, value,
 typeof(upstream)='text' AND typeof(repo)='text' AND typeof(state)='text' AND json_valid(value) AS ok FROM issues`

func issueFactQuery(ids []int64) (string, []any) {
	query, args := issueFactColumns, []any{}
	if ids != nil {
		query += ` WHERE id IN (` + strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",") + `)`
		for _, id := range ids {
			args = append(args, id)
		}
	}
	// OFFSET prevents flattening, which would inline json_valid at every use of ok.
	return query + ` ORDER BY id LIMIT -1 OFFSET 0) AS i`, args
}

// readIssueFacts reads the facts of the given issues (nil: all), ordered by
// ID. A malformed record is marked instead of failing the read.
func readIssueFacts(ctx context.Context, tx *sql.Tx, ids []int64) ([]issueFact, error) {
	query, args := issueFactQuery(ids)
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	facts := []issueFact{}
	for rows.Next() {
		var f issueFact
		var ok bool
		var status, kind, branch, updated, releasedIn, labels, closed any
		var memberships string
		if err := rows.Scan(&f.id, &f.revision, &f.upstream, &f.repo, &f.state, &f.priority, &ok, &status, &kind, &f.updated, &branch, &updated, &f.floor, &releasedIn, &memberships, &labels, &closed); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(memberships), &f.milestones); err != nil {
			return nil, undecodable(issueRecord, err)
		}
		if len(f.milestones) == 0 {
			f.milestones = nil
		}
		f.malformed = !ok
		f.workStatus, _ = status.(string)
		f.kind, _ = kind.(string)
		f.branch, _ = branch.(string)
		f.updatedAt, _ = updated.(string)
		f.releasedIn, _ = releasedIn.(string)
		f.closedAt, _ = closed.(string)
		labelJSON, _ := labels.(string)
		f.labelsKnown = json.Unmarshal([]byte(labelJSON), &f.labels) == nil
		facts = append(facts, f)
	}
	return facts, rows.Err()
}

// noteIssueWrite records an issue written by the open write transaction; the
// write slot orders these accesses.
func (s *Store) noteIssueWrite(id int64) {
	s.issueWrites = append(s.issueWrites, id)
}

// noteAudit records the audit head before and after an audit row of the open
// write transaction; the write slot orders these accesses.
func (s *Store) noteAudit(before, after int64) {
	if s.auditSpan[1] == 0 {
		s.auditSpan[0] = before
	}
	s.auditSpan[1] = after
}

// commitWrite commits the write transaction and, when it wrote issues or
// audit rows, replaces their facts and audit head in the same critical
// section. Any doubt drops the cache for a rebuild: a failed fact read, an
// uncertain commit, or an audit head that another process moved.
func (s *Store) commitWrite(ctx context.Context, tx *sql.Tx) error {
	ids, audit := s.issueWrites, s.auditSpan
	s.issueWrites, s.auditSpan = nil, [2]int64{}
	if len(ids) == 0 && audit[1] == 0 {
		return tx.Commit()
	}
	var written []issueFact
	var readErr error
	if len(ids) > 0 {
		written, readErr = readIssueFacts(ctx, tx, ids)
	}
	c := &s.issueFacts
	c.mu.Lock()
	defer c.mu.Unlock()
	err := tx.Commit()
	c.generation++
	if err != nil || readErr != nil || c.facts == nil || audit[1] != 0 && c.audit != audit[0] {
		c.facts = nil
		return err
	}
	if audit[1] != 0 {
		c.audit = audit[1]
	}
	if len(ids) == 0 {
		return nil
	}
	touched := map[int64]bool{}
	for _, id := range ids {
		touched[id] = true
	}
	facts := slices.DeleteFunc(slices.Clone(c.facts), func(f issueFact) bool { return touched[f.id] })
	facts = append(facts, written...)
	slices.SortFunc(facts, func(a, b issueFact) int { return cmp.Compare(a.id, b.id) })
	c.facts = facts
	return nil
}

// snapshotFacts pins the read snapshot and returns the facts that match it,
// or the error that kept them from being read.
func (s *Store) snapshotFacts(ctx context.Context, tx *sql.Tx) ([]issueFact, error) {
	var head int64
	c := &s.issueFacts
	c.mu.Lock()
	err := tx.QueryRowContext(ctx, `SELECT id FROM audit_head WHERE singleton=1`).Scan(&head)
	facts, audit, generation := c.facts, c.audit, c.generation
	c.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if audit != head {
		facts = nil
	}
	if same, err := sameIssueKeys(ctx, tx, facts); err != nil || same {
		return facts, err
	}
	if facts, err = readIssueFacts(ctx, tx, nil); err != nil {
		return nil, err
	}
	c.mu.Lock()
	if c.generation == generation {
		c.facts, c.audit = facts, head
	}
	c.mu.Unlock()
	return facts, nil
}

// sameIssueKeys compares the snapshot's issue IDs and revisions with facts.
func sameIssueKeys(ctx context.Context, tx *sql.Tx, facts []issueFact) (bool, error) {
	if facts == nil {
		return false, nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT id, revision FROM issues ORDER BY id`)
	if err != nil {
		return false, err
	}
	defer func() { _ = rows.Close() }()
	i := 0
	for rows.Next() {
		var id, revision int64
		if err := rows.Scan(&id, &revision); err != nil {
			return false, err
		}
		if i == len(facts) || facts[i].id != id || facts[i].revision != revision {
			return false, nil
		}
		i++
	}
	return i == len(facts), rows.Err()
}

// cachedTotals applies the scan's totals rules to facts. It declines a
// malformed issue in the set, which only the scan reports.
func (l issueList) cachedTotals(page *stateport.IssuePage, facts []issueFact) bool {
	newer := newerThan(page.Issues, l.filter)
	var c model.IssueCounts
	var oldest string
	var oldestDay float64
	total, offset := 0, 0
	for i := range facts {
		v := facts[i]
		listed, known := l.lists(&v, l.in)
		if !known {
			return false
		}
		if !listed {
			continue
		}
		c.CountIssue(l.views[v.id], v.observedStatus(), 1)
		c.CountPriority(l.views[v.id], v.priority, 1)
		if v.finished() && (oldest == "" || v.updated.Float64 < oldestDay) {
			oldest, oldestDay = v.updatedAt, v.updated.Float64
		}
		if l.selects(&v) {
			total++
			if v.id > newer {
				offset++
			}
		}
	}
	page.Counts, page.Total, page.Offset = c, total, offset
	if oldest != "" {
		at, err := time.Parse(time.RFC3339Nano, oldest)
		if err != nil {
			return false
		}
		page.Finished = &model.IssueFinished{Count: c.Merged, OldestAt: &at}
	}
	return true
}

// lists is the set rule: scope, repository, then kind; a malformed record in
// scope and repository is unknown.
func (l issueList) lists(v *issueFact, in func(*issueFact) bool) (listed, known bool) {
	if !in(v) || l.filter.Repo != "" && v.repo != l.filter.Repo {
		return false, true
	}
	if v.malformed {
		return false, false
	}
	if !l.filter.IncludesKind(model.IssueKind(v.kind)) || !l.filter.IncludesPriority(v.priority) || l.filter.Query != "" && !l.searchMatches[v.id] {
		return false, true
	}
	return l.metadataMatches(v)
}

// metadataMatches shares exact label and milestone scope with page selection and totals.
func (l issueList) metadataMatches(v *issueFact) (bool, bool) {
	f := l.filter
	if f.Label != "" {
		if !v.labelsKnown {
			return false, false
		}
		if !slices.Contains(v.labels, f.Label) {
			return false, true
		}
	}
	if f.Unassigned && len(v.milestones) > 0 {
		return false, true
	}
	if len(f.MilestoneIDs()) == 0 {
		return true, true
	}
	if l.parents == nil {
		return false, false
	}
	return factInMilestones(*v, l.parents), true
}

// selects is the selection rule over a listed record.
func (l issueList) selects(v *issueFact) bool {
	f := l.filter
	state := f.State == "" || f.State == "all" || v.state == f.State
	view := f.MatchesView(l.views[v.id])
	status := l.views[v.id]
	if f.WorkStatus == "released" && status == "merged" && v.observedStatus() == "released" {
		status = "released"
	}
	return view && state && (f.WorkStatus == "" || status == string(f.WorkStatus)) && (!f.Working || l.views[v.id] == "working")
}

// snapshotDelivery applies scope and each issue's floor to repository evidence.
// Evidence is independent of issue edits, caller scopes and list filters.
func (s *Store) snapshotDelivery(ctx context.Context, tx *sql.Tx, facts []issueFact, scope issueScope) ([]issueFact, map[int64]string, error) {
	repos := []string{}
	for i := range facts {
		f := &facts[i]
		if f.visibleDelivery(scope) && !slices.Contains(repos, f.repo) {
			repos = append(repos, f.repo)
		}
	}
	evidence, err := s.snapshotEvidence(ctx, tx, repos)
	if err != nil {
		return facts, nil, err
	}
	delivery := map[int64]string{}
	facts = slices.Clone(facts)
	for i := range facts {
		f := &facts[i]
		if !f.visibleDelivery(scope) {
			continue
		}
		f.delivery = "none"
		if f.state == "closed" && f.releasedIn != "" {
			f.delivery = "released"
		} else if f.floor.Valid {
			d := deliveryDate{}
			if f.branch != "" {
				d = evidence[f.repo][f.branch]
			}
			batch := evidence[f.repo][model.IssueDeliveryKey(f.id)]
			d.landed = max(d.landed, batch.landed)
			d.released = max(d.released, batch.released)
			f.delivery = d.after(f.floor.Float64, false)
		}
		delivery[f.id] = f.delivery
	}
	return facts, delivery, nil
}

func (v *issueFact) visibleDelivery(scope issueScope) bool {
	return v.kind == "manual" && v.visibleRepository(scope)
}

func (v *issueFact) visibleRepository(scope issueScope) bool {
	if v.repo == "" || !scope.in(v) {
		return false
	}
	upstream := upstreamOf(v.repo)
	if v.upstream == upstream {
		return true
	}
	code := issueFact{repo: v.repo, upstream: upstream}
	return scope.in(&code)
}

func (v issueFact) finished() bool {
	return v.state == "open" && (v.delivery == "merged" || v.delivery == "released")
}

// observedStatus matches the delivery projection used by SQL selections.
func (v issueFact) observedStatus() string {
	if v.delivery != "" && v.delivery != "none" {
		return v.delivery
	}
	return v.workStatus
}
