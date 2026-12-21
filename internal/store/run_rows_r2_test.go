package store

import (
	"fmt"
	"github.com/oberthci/oberth/internal/model"
	"math/rand"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/quick"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestRunRowsUnusedMalformedBindingKeepsProjection(t *testing.T) {
	s, _ := sizedListCostFixture(t, 1)
	_, err := s.writer.ExecContext(t.Context(), `INSERT INTO payloads(digest,value) VALUES('readable-main','{"default_branch":{"ref":"refs/heads/main"}}'); UPDATE runs SET admission=json_set(admission,'$.source_bindings',json('[{"descriptor":{"kind":"main"},"export":{"$payload":"readable-main"}},"unused malformed binding"]')) WHERE id='list-cost-1'`)
	requireOK(t, err)
	f := stateport.RunFilter{Limit: 100}
	q, args := runListQuery(f, 0)
	for range 2 {
		want := differentialHistory(t, s, q, args)
		got, err := s.Runs(t.Context(), f)
		requireOK(t, err)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("readable projection changed: got=%+v want=%+v", got, want)
		}
		commitListNoise(t, s)
	}
}

func TestRunRowsPagingOverCapacityUsesOriginalWork(t *testing.T) {
	s, repos := sizedListCostFixture(t, 1240)
	db, meter := meteredReaders(s, true)
	requireOK(t, s.readers.Close())
	s.readers = db
	for round := range 2 {
		commitListNoise(t, s)
		meter.queries.Store(0)
		meter.decoded.Store(0)
		pages, returned := 0, 0
		f := stateport.RunFilter{Limit: 100}
		for {
			rows, err := s.Runs(t.Context(), f)
			requireOK(t, err)
			pages++
			returned += len(rows)
			if len(rows) < 100 {
				break
			}
			f.Before = rows[len(rows)-1].Sequence
		}
		for _, repo := range repos {
			rows, err := s.Runs(t.Context(), stateport.RunFilter{Limit: 100, Repositories: []string{repo}})
			requireOK(t, err)
			pages++
			returned += len(rows)
		}
		if meter.queries.Load() != int64(pages) {
			t.Fatalf("round=%d pages=%d queries=%d; want one query/page", round, pages, meter.queries.Load())
		}
		if meter.decoded.Load() > int64(returned) {
			t.Fatal("projection decoded rows twice", meter.decoded.Load(), returned)
		}
		if len(s.runRows.values) > 100 {
			t.Fatal("paging filled the first-page working set", len(s.runRows.values))
		}
		t.Logf("round=%d pages=%d returned=%d decoded=%d queries=%d retained=%d", round, pages, returned, meter.decoded.Load(), meter.queries.Load(), len(s.runRows.values))
	}
}

func TestRunRowsMutatedFactsMatchOriginalProjection(t *testing.T) {
	property := func(input []uint8) bool {
		s, _ := listDifferentialFixture(t)
		facts := append([]uint8{0, 1, 2, 3, 4, 5, 6, 7, 8}, input...)
		if len(facts) > 40 {
			facts = facts[:40]
		}
		for i, fact := range facts {
			mutateRunListFact(t, s, listFact{kind: int(fact % 9), id: fmt.Sprintf("diff-%d", (int(fact)*7+i)%54), step: i})
			filters := []stateport.RunFilter{{Limit: 100}, {Limit: 100, CurrentRefs: true, Latest: true}, {Limit: 100, Active: true}, {Limit: 100, RefGlob: "refs/heads/*"}}
			for index, filter := range filters {
				query, args := runListQuery(filter, 0)
				want := differentialHistory(t, s, query, args)
				got, err := s.Runs(t.Context(), filter)
				requireOK(t, err)
				if index == 0 && len(s.runRows.values) == 0 {
					t.Fatal("property fixture did not exercise retained rows")
				}
				if !reflect.DeepEqual(got, want) {
					t.Logf("mutation=%d kind=%d filter=%+v", i, fact%9, filter)
					return false
				}
			}
		}
		return true
	}
	requireOK(t, quick.Check(property, &quick.Config{MaxCount: 8, Rand: rand.New(rand.NewSource(2343))}))
}

type listFact struct {
	kind, step int
	id         string
}

func mutateRunListFact(t *testing.T, s *Store, f listFact) {
	t.Helper()
	r, err := s.LookupRun(t.Context(), nil, f.id)
	requireOK(t, err)
	exec := func(query string, args ...any) {
		_, e := s.writer.ExecContext(t.Context(), query, args...)
		requireOK(t, e)
	}
	switch f.kind {
	case 0: // State changes, including observations without a control revision.
		status := []string{"queued", "running", "passed", "failed", "cancelled", "rejected"}[f.step%6]
		exec(`UPDATE runs SET status=?,summary=json_set(summary,'$.status',?) WHERE id=?`, status, status, f.id)
	case 1: // Hold facts in the saved observation and immutable receive origin.
		r.Origin.AssistRequested = !r.Origin.AssistRequested
		exec(`UPDATE runs SET origin=?,summary=json_set(summary,'$.display_reason','held for a fix') WHERE id=?`, encode(r.Origin), f.id)
	case 2: // A later native attempt and its independently changing diagnostics.
		exec(`INSERT INTO native_steps(run_id,value) VALUES(?,?) ON CONFLICT(run_id) DO UPDATE SET value=excluded.value`, f.id, fmt.Sprintf(`[{"plan_path":"build","status":"running","attempts":[{"node_id":"attempt-%d","status":"running","attempt":%d}]}]`, f.step, f.step+1))
		exec(`UPDATE runs SET steps_running=?,summary=json_set(summary,'$.detail',?) WHERE id=?`, f.step+1, fmt.Sprint("attempt ", f.step), f.id)
	case 3: // Availability and the resume deadline are not a control revision.
		r.Origin.ResumeAvailability.UID = "property-native"
		r.Origin.ResumeAvailability.Available = f.step%2 == 0
		r.Origin.ResumeAvailability.Until = s.options.Clock().Add(time.Duration(f.step-20) * time.Second)
		exec(`UPDATE runs SET origin=? WHERE id=?`, encode(r.Origin), f.id)
	case 4: // A sibling can change latest selection without editing the old run.
		id := fmt.Sprint("property-sibling-", f.step)
		exec(`INSERT INTO runs(id,repo_id,ref,status,release,origin,summary,admission,step_count,steps_planned_exact,steps_pending)
 SELECT ?,repo_id,ref,status,release,origin,json_set(summary,'$.id',?),admission,step_count,steps_planned_exact,steps_pending FROM runs WHERE id=?`, id, id, f.id)
	case 5:
		mutateRunListLink(t, s, r, f.step)
	case 6: // Received branch deletion changes current-ref filtering.
		tx, e := s.writer.BeginTx(t.Context(), nil)
		requireOK(t, e)
		requireOK(t, indexReceivedHeads(t.Context(), tx, receivedIndexEntry{repoID: r.RepositoryID, ref: r.Ref}))
		requireOK(t, tx.Commit())
	case 7: // Repository archival is a separate committed fact.
		exec(`UPDATE repositories SET archived=NOT archived WHERE id=?`, r.RepositoryID)
	case 8: // Resumption provenance changes evidence and public advice inputs.
		r.Origin.ResumedFrom = fmt.Sprint("property-original-", f.step)
		exec(`UPDATE runs SET origin=? WHERE id=?`, encode(r.Origin), f.id)
	}
}

func mutateRunListLink(t *testing.T, s *Store, r stateport.Run, step int) {
	issue := model.Issue{ID: int64(100000 + step), Revision: 1, Kind: model.IssueManual, Title: "property link", Repo: r.Repo, Upstream: "origin", Branch: r.Ref, State: model.IssueOpen, CreatedAt: s.options.Clock(), UpdatedAt: s.options.Clock()}
	_, err := s.writer.ExecContext(t.Context(), `INSERT INTO issues(id,revision,upstream,repo,state,value) VALUES(?,1,'origin',?,'open',?)`, issue.ID, issue.Repo, encode(issue))
	requireOK(t, err)
	links, _, e := s.RunIssuesForRun(t.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, stateport.IssueBranch{Repo: r.Repo, Ref: r.Ref}, r.ID)
	requireOK(t, e)
	if strings.HasPrefix(r.Ref, "refs/heads/") && !slices.ContainsFunc(links, func(link model.Issue) bool { return link.ID == issue.ID }) {
		t.Fatal("new issue link was hidden")
	}
}
