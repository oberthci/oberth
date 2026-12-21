package contracttest

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// RunPort is the narrow owner contract exercised by service stores and fakes.
type RunPort interface {
	stateport.RunIssueReader
	CreateIssue(context.Context, stateport.Action, model.Issue) (model.Issue, error)
	Subscribe(stateport.ChangeScope) stateport.Subscription
	ReceivedHeads(context.Context, stateport.ReceivedRef) ([]string, error)
	AcceptBatch(context.Context, stateport.BatchAcceptance) (stateport.AcceptanceResult, error)
	AcceptedRuns(context.Context, string) ([]stateport.Run, error)
	Run(context.Context, string) (stateport.Run, error)
	LookupRun(context.Context, []string, string) (stateport.Run, error)
	RunState(context.Context, string) (stateport.RunState, error)
	ResolveRun(context.Context, []string, string) (stateport.Run, error)
	RunByCommit(context.Context, []string, string) (stateport.Run, error)
	RunByRef(context.Context, []string, string) (stateport.Run, error)
	ReadRunList(context.Context, stateport.RunListFilter, *time.Time, func(stateport.Run) bool) (stateport.RunListPage, error)
	RunCountGroups(context.Context, stateport.RunFilter) ([]stateport.RunCountGroup, error)
	Runs(context.Context, stateport.RunFilter) ([]stateport.Run, error)
	RecentRuns(context.Context, []string, int) (map[string][]stateport.RunMark, error)
	Steps(context.Context, string) ([]stepmodel.RunStep, error)
	SaveProgress(context.Context, string, stateport.Progress) error
	BeginPurge(context.Context, stateport.Action, string, string) error
	FinishPurge(context.Context, stateport.Action, string, string) error
	PurgeReceipt(context.Context, string) (stateport.PurgeReceipt, error)
	Finish(context.Context, stateport.Action, stateport.RunUpdate) error
	Cancel(context.Context, stateport.Action, stateport.RunCancellation) (stateport.Obligation, error)
	Obligations(context.Context, string) ([]stateport.Obligation, error)
	Events(context.Context, stateport.EventFilter) (model.EventPage, error)
	RepositoryScope(context.Context, []string) ([]string, error)
	Repository(context.Context, string, []string) (stateport.Repository, error)
	Repositories(context.Context, stateport.CatalogFilter) ([]stateport.Repository, error)
}

// RunFixture supplies preparation and authority facts independently of storage.
type RunFixture struct {
	Port          RunPort
	Admit         func(*testing.T, string, model.CIRequest) *admissioncontract.PreparedAdmission
	Repository    func(*testing.T, string)
	Archive       func(*testing.T, string)
	NativeAdvance func(*testing.T, string)
	Nodes         func(*testing.T, string, []stateport.Node)
	Prune         func(*testing.T)
	Audit         func(*testing.T) []model.AuditAction
	Publication   func(context.Context, string) (model.Publication, error)
	Emit          func(context.Context, []stateport.EventWrite) error
}

type RunCase struct {
	ID, Repo, Ref, Actor, Commit, Object string
	Trigger                              model.RunTrigger
}

// RunSuite runs unchanged against each real or in-memory consumer store.
func RunSuite(t *testing.T, factory func(*testing.T) RunFixture) {
	for name, check := range map[string]func(*testing.T, RunFixture){
		"cpu_advisory":          checkCPUAdvisory,
		"lookup_record":         checkLookupRecord,
		"plan_step_shape":       checkPlanStepShape,
		"native_step_shape":     checkNativeStepShape,
		"run_start":             checkRunStart,
		"queued_reason":         checkQueuedReason,
		"malformed_acceptance":  checkMalformedAcceptance,
		"progress_finish":       checkProgressFinish,
		"progress_events":       checkProgressEvents,
		"initial_events":        checkInitialEvents,
		"acceptance_rollback":   checkAcceptanceRollbackResult,
		"sealed_decision":       checkSealedDecision,
		"rejected_rerun":        checkRejectedAndRerun,
		"requested_workflow":    checkRequestedWorkflow,
		"stale_verdict":         checkStaleVerdict,
		"purge":                 checkRunPurge,
		"acceptance":            checkRunAcceptance,
		"queries":               checkRunQueries,
		"list_facets":           checkRunListFacets,
		"list_hold_scope":       checkRunListHoldScope,
		"list_patching_actor":   checkRunListPatchingActor,
		"latest_newer":          checkLatestNewer,
		"latest_cursor":         checkLatestCursor,
		"latest_repository":     checkLatestRepository,
		"latest_filtered":       checkLatestFiltered,
		"current_refs":          checkCurrentRefs,
		"current_ref_histories": checkCurrentRefHistories,
		"recent_runs":           checkRecentRuns,
		"commit_prefix":         checkCommitPrefix,
		"scope_catalog":         checkScopeCatalog,
		"cancel":                checkCancellation,
		"cancel_race":           checkCancellationRace,
		"wakeups":               checkCommitWakeups,
		"holds_verdict":         checkHoldsAndVerdict,
		"events":                checkRunEvents,
		"finished_event":        checkRunFinished,
		"run_issue_links":       checkRunIssueLinks,
		"held_event_filters":    checkHeldEventFilters,
		"mixed_receive":         checkMixedReceive,
		"received_heads":        checkReceivedHeads,
		"received_chain":        checkReceivedChain,
		"resume_fallback":       checkPushResumeFallbackReceipt,
	} {
		t.Run(name, func(t *testing.T) { check(t, factory(t)) })
	}
}

func batchFor(t *testing.T, f RunFixture, c RunCase) stateport.BatchAcceptance {
	t.Helper()
	if c.Repo == "" {
		c.Repo = "origin/team/repo"
	}
	if c.Ref == "" {
		c.Ref = "refs/heads/main"
	}
	if c.Commit == "" {
		c.Commit = strings.Repeat("a", 40)
	}
	if c.Object == "" {
		c.Object = c.Commit
	}
	if c.Actor == "" {
		c.Actor = "operator"
	}
	if c.Trigger == "" {
		c.Trigger = model.TriggerBranch
	}
	r := model.CIRequest{ReceiveID: "receive-" + c.ID, Repo: c.Repo, Ref: c.Ref, ObjectSHA: c.Object, CommitSHA: new(c.Commit), Actor: actor.Actor{Identity: c.Actor, AuthMethod: "cert"}, Trigger: c.Trigger}
	p := f.Admit(t, c.ID, r)
	return stateport.BatchAcceptance{ReceiveID: r.ReceiveID, Repository: r.Repo, Actor: r.Actor, Runs: []stateport.Acceptance{{Request: r, Prepared: p}}}
}

func acceptOneRun(t *testing.T, f RunFixture, c RunCase) stateport.Run {
	t.Helper()
	recorded, err := f.Port.AcceptBatch(t.Context(), batchFor(t, f, c))
	rows, fresh := recorded.Runs, recorded.Fresh
	mustRun(t, err)
	if !fresh || len(rows) != 1 {
		t.Fatal("accept did not create one run", rows, fresh)
	}
	return rows[0]
}

func mustRun(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func runCode(t *testing.T, err error, code publicerr.Code) {
	t.Helper()
	if err == nil || publicerr.Classify(err).Code() != code {
		t.Fatal("wrong refusal", err, code)
	}
}
func unchangedSignal(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
		t.Fatal("failed or unchanged transaction signaled")
	default:
	}
}
func changedSignal(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	default:
		t.Fatal("committed fact did not signal")
	}
}
func runEvent(r stateport.Run, key string) stateport.EventWrite {
	return stateport.EventWrite{Event: model.AgentEvent{Repo: r.Repo, RunID: r.ID, Kind: string(model.EventRunUpdated), At: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), Summary: key}, Dedupe: key}
}

func checkCPUAdvisory(t *testing.T, f RunFixture) {
	b := batchFor(t, f, RunCase{ID: strings.Repeat("c", 32)})
	view := b.Runs[0].Prepared.View()
	finding := admissioncontract.Finding{Advisory: true, Code: "cpu_request", Path: "build", Reason: "CPU request exceeds typical use", Remedy: "CPU request 1000m; typical use 80m"}
	view.Findings = []admissioncontract.Finding{finding}
	var err error
	b.Runs[0].Prepared, err = admissioncontract.Seal(view)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.Port.AcceptBatch(t.Context(), b); err != nil {
		t.Fatal(err)
	}
	got, err := f.Port.LookupRun(t.Context(), []string{b.Repository}, view.RunID)
	if err != nil || len(got.Findings) != 1 || got.Findings[0] != finding {
		t.Fatal("accepted advisory missing", got, err)
	}
	got.Findings[0].Reason = "caller mutation"
	again, err := f.Port.LookupRun(t.Context(), []string{b.Repository}, view.RunID)
	if err != nil || len(again.Findings) != 1 || again.Findings[0] != finding {
		t.Fatal("caller changed accepted advisory", again, err)
	}
}
