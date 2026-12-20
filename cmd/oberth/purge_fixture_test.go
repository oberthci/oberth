package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/store"
	purgefixture "github.com/oberthci/oberth/internal/store/storetest"
	"github.com/oberthci/oberth/internal/storetest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

// purgeDatabase composes public store calls with independent SQL inspection.
// The barriers belong to these tests; production stores retain private hooks.
type purgeDatabase struct {
	*store.Store
	sql        *sql.DB
	path       string
	purgeFault func(string) error
}

func newPurgeDatabase(t *testing.T) *purgeDatabase {
	t.Helper()
	path := filepath.Join(t.TempDir(), "state.sqlite")
	options := purgeStoreOptions()
	s, err := openDefaultFixtureStore(t, path, options)
	archiveTestOK(t, err)
	return purgeDatabaseFixture(t, s, path)
}
func purgeStoreOptions() store.Options {
	return store.DefaultOptions(func() time.Time { return time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC) })
}
func purgeDatabaseFixture(t *testing.T, s *store.Store, path string) *purgeDatabase {
	t.Helper()
	t.Cleanup(func() { archiveTestOK(t, s.Close()) })
	db, err := sql.Open("sqlite", path+"?_txlock=immediate&_pragma=busy_timeout(5000)")
	archiveTestOK(t, err)
	t.Cleanup(func() { archiveTestOK(t, db.Close()) })
	return &purgeDatabase{Store: s, sql: db, path: path}
}
func (s *purgeDatabase) step(point string) error {
	if s.purgeFault != nil {
		return s.purgeFault(point)
	}
	return nil
}
func (s *purgeDatabase) CommitArchive(ctx context.Context, id string, p logcontract.ArchiveProof) error {
	if err := s.step("handoff.before-acquire"); err != nil {
		return err
	}
	return s.Store.CommitArchive(ctx, id, p)
}
func (s *purgeDatabase) BeginArchivePurge(ctx context.Context, a stateport.Action, in store.ArchiveTransfer) error {
	if err := s.step("begin.before-acquire"); err != nil {
		return err
	}
	if err := s.Store.BeginArchivePurge(ctx, a, in); err != nil {
		return err
	}
	return s.step("begin.after-commit")
}
func (s *purgeDatabase) RecordArchiveRemoval(ctx context.Context, id, receipt string, p logcontract.ArchiveRemoval) error {
	if err := s.step("removal.before-acquire"); err != nil {
		return err
	}
	return s.Store.RecordArchiveRemoval(ctx, id, receipt, p)
}
func (s *purgeDatabase) FinishPurge(ctx context.Context, a stateport.Action, id, receipt string) error {
	if err := s.step("finish.before-acquire"); err != nil {
		return err
	}
	return s.Store.FinishPurge(ctx, a, id, receipt)
}
func purgeAccepted(t *testing.T, s *purgeDatabase, id string, assist bool) (stateport.Run, stateport.Acceptance) {
	t.Helper()
	repo := storetest.Repository(t, s.Store)
	sha := strings.Repeat("a", 40)
	request := model.CIRequest{ReceiveID: "receive-" + id, Repo: repo.Canonical, Ref: "refs/heads/main", ObjectSHA: sha, CommitSHA: &sha, Actor: actor.Actor{Identity: "operator", AuthMethod: "cert"}, Trigger: model.TriggerBranch, Assist: new(assist)}
	prepared, err := admissioncontract.Seal(admissioncontract.PreparedView{RunID: id, Repository: request.Repo, Ref: request.Ref, ObjectSHA: sha, CommitSHA: sha, Trigger: request.Trigger, Workflow: &wf.Workflow{}, Plan: admissioncontract.Plan{Exact: true, Entries: []admissioncontract.PlanEntry{{Path: "build", Name: "build"}}}})
	archiveTestOK(t, err)
	input := stateport.Acceptance{Request: request, Prepared: prepared}
	r, err := purgeAccept(t.Context(), s, input)
	archiveTestOK(t, err)
	return r, input
}
func purgeAccept(ctx context.Context, s *purgeDatabase, input stateport.Acceptance) (stateport.Run, error) {
	result, err := s.AcceptBatch(ctx, stateport.BatchAcceptance{ReceiveID: input.Request.ReceiveID, Repository: input.Request.Repo, Actor: input.Request.Actor, Runs: []stateport.Acceptance{input}})
	if err != nil {
		return stateport.Run{}, err
	}
	return result.Runs[0], nil
}
func purgeReacceptance(t *testing.T, input stateport.Acceptance, id string) stateport.Acceptance {
	t.Helper()
	view := input.Prepared.View()
	view.RunID = id
	var err error
	input.Prepared, err = admissioncontract.Seal(view)
	archiveTestOK(t, err)
	input.Request.ReceiveID = "receive-" + id
	return input
}
func purgeRunBinding(r stateport.Run) nativebinding.RunBinding {
	return nativebinding.RunBinding{RunID: r.ID, RepositoryID: r.RepositoryID, Revision: sourcecontract.Revision{Repository: r.Repo, Commit: *r.CommitSHA}, Ref: r.Ref, Trigger: string(r.Origin.Trigger), Identity: r.Admission.Digest, SpecSHA256: r.Admission.SpecDigest, Workflow: nativebinding.Object{Namespace: "runs", Name: "workflow", UID: "uid"}}
}
func purgePublicationIntent(r stateport.Run) stateport.PublicationIntent {
	return stateport.PublicationIntent{Publication: model.Publication{ID: "publication", RunID: r.ID, Repo: r.Repo, Ref: r.Ref, ObjectSHA: r.ObjectSHA, PreviousSHA: new(strings.Repeat("b", 40)), Actor: "operator"}}
}
func compositionProtectionCreator(t *testing.T, s *purgeDatabase, r stateport.Run, kind string) func() error {
	t.Helper()
	a := stateport.Action{Actor: "operator"}
	if kind == "promotion" {
		p := model.Promotion{ID: "promotion", Repo: r.Repo, SourceRunID: r.ID, SourceSHA: r.ObjectSHA, ResultSHA: r.ObjectSHA, Actor: a.Actor, Caller: actor.Actor{Identity: a.Actor}}
		return func() error { return s.PreparePromotion(t.Context(), a, p) }
	}
	archiveTestOK(t, s.PreparePublication(t.Context(), a, purgePublicationIntent(r)))
	_, err := s.StartPublicationAttempt(t.Context(), a, stateport.PublicationAttempt{ID: "publication"})
	archiveTestOK(t, err)
	archiveTestOK(t, s.SettlePublication(t.Context(), a, stateport.PublicationResult{ID: "publication", Attempt: 1}))
	return func() error {
		return s.RetryPublication(t.Context(), a, stateport.PublicationAttempt{ID: "publication", ExpectedAttempts: 1})
	}
}
func purgeAuditHead(t *testing.T, db *sql.DB) stateport.AuditHead {
	t.Helper()
	return purgefixture.ArchiveAuditHead(t, db)
}
func purgeRequireCode(t *testing.T, err error, code publicerr.Code) {
	t.Helper()
	if err == nil || publicerr.Classify(err).Code() != code {
		t.Fatal("unexpected refusal", err, code)
	}
}
func purgeJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}
