package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	storefake "github.com/oberthci/oberth/internal/stateport/fake"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// TestUIExampleServer serves fixed examples only when explicitly invoked.
// OBERTH_UI_EXAMPLE=127.0.0.1:8099 go test ./internal/api -run '^TestUIExampleServer$' -v
func TestUIExampleServer(t *testing.T) {
	address := os.Getenv("OBERTH_UI_EXAMPLE")
	if address == "" {
		t.Skip("set OBERTH_UI_EXAMPLE to serve fixed examples")
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("OBERTH_UI_ORIGIN", "http://"+listener.Addr().String())
	f := uiExample(t)
	handler := f.server.Handler()
	if os.Getenv("OBERTH_UI_PROGRESS") != "" {
		handler = progressExample(t)
	}
	if os.Getenv("OBERTH_UI_HELD_LOG") != "" {
		handler = heldLogExample(t)
	}
	if os.Getenv("OBERTH_UI_HOLD_RELEASE") != "" {
		handler = holdReleaseExample(t)
	}
	if os.Getenv("OBERTH_UI_LOG_PANE_LIVE") != "" {
		handler = liveLogPaneExample(t)
	}
	if os.Getenv("OBERTH_UI_INITIAL_READ") != "" {
		handler = delayInitialRead(handler)
	}
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 30 * time.Second}
	ctx, stop := signal.NotifyContext(t.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() { <-ctx.Done(); _ = server.Close() }()
	t.Log("Fixed examples at http://" + listener.Addr().String() + "/runs")
	if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		t.Fatal(err)
	}
}

// A fixture can deliver the headers and leave the first response body pending
// until the browser cancels it. Requests after a reload use the real handler.
func delayInitialRead(next http.Handler) http.Handler {
	var reads sync.Map
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := r.Header.Get("X-Example-Initial-Read")
		if name != "" {
			if _, seen := reads.LoadOrStore(name, true); !seen {
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("X-Example-Delayed", "true")
				_ = http.NewResponseController(w).Flush()
				<-r.Context().Done()
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func uiExample(t *testing.T) *fixture {
	t.Helper()
	at := time.Date(2026, 11, 16, 14, 0, 0, 0, time.UTC)
	end := at.Add(48 * time.Second)
	sha := "1234567890abcdef1234567890abcdef12345678"
	steps := []stepmodel.RunStep{
		{Path: "z-checkout", Name: "checkout", ParallelGroup: 1, Status: stepmodel.StepPassed, StartedAt: &at, FinishedAt: &end},
		{Path: "y-build", Name: "install-release-support-and-golangci-lint", ParallelGroup: 1, Status: stepmodel.StepPassed, CredentialIntent: true, StartedAt: &at, FinishedAt: &end},
		{Path: "x-test", Name: "test", ParallelGroup: 2, Status: stepmodel.StepFailed, StartedAt: &at, FinishedAt: &end, AttemptCount: 2, DisplayReason: "test failed: exit 2", Detail: "The test command exited with code 2.", Attempts: []stepmodel.StepAttempt{{NodeID: "attempt-one", PodName: logPanePod, Status: stepmodel.StepFailed}, {NodeID: "attempt-two", PodName: logPanePod, Status: stepmodel.StepFailed}}, Logs: append(logPaneSelectors("attempt-one"), logPaneSelectors("attempt-two")...)},
		{Path: "w-publish", Name: "publish", ParallelGroup: 2, Status: stepmodel.StepPassed, StartedAt: &at, FinishedAt: &end},
	}
	runs := []apicontract.RunRecord{
		{RunSummary: stepmodel.RunSummary{ID: "11111111", Repo: "origin/team/api", Ref: "main", Status: stepmodel.RunPassed, CreatedAt: at, StartedAt: &at, FinishedAt: &end, CommitSHA: &sha, ObjectSHA: sha}, RunCause: model.RunCause{Actor: "owner", Trigger: model.TriggerPromotion}},
		{RunSummary: stepmodel.RunSummary{ID: "22222222", Repo: "origin/team/api", Ref: "fix-login", Status: stepmodel.RunFailed, DisplayReason: "test failed: exit 2", CreatedAt: at, StartedAt: &at, FinishedAt: &end, CommitSHA: &sha, ObjectSHA: sha, Failure: &stepmodel.FailureRecord{Step: "x-test", Name: "test", NodeID: "attempt-two"}}, RunCause: model.RunCause{Actor: "worker", Trigger: model.TriggerBranch, AssistRequested: true}},
		{RunSummary: stepmodel.RunSummary{ID: "33333333", Repo: "origin/team/web", Ref: "feature/search", Status: stepmodel.RunRunning, DisplayReason: "waiting for an available build node soon", CreatedAt: at, StartedAt: &at, CommitSHA: &sha, ObjectSHA: sha}, RunCause: model.RunCause{Actor: "oberth:scheduler", Trigger: model.TriggerSchedule, ScheduleEntry: "nightly"}},
		{RunSummary: stepmodel.RunSummary{ID: "44444444", Repo: "mirror/tools/cli", Ref: "main", Status: stepmodel.RunQueued, DisplayReason: "waiting for execution", CreatedAt: at, ObjectSHA: sha}, RunCause: model.RunCause{Actor: "worker", Trigger: model.TriggerBranch, RerunOf: strings.Repeat("22222222", 4)}},
	}
	for index := range runs {
		runs[index].ID = strings.Repeat(runs[index].ID, 4)
		runs[index].Ref = "refs/heads/" + runs[index].Ref
		runs[index].Steps = steps
		runs[index].LogicalStepCounts = stepmodel.LogicalStepCounts{Total: 4, Exact: true, Passed: 3, Failed: 1}
	}
	parallel := parallelExample(t, runs[1])
	summaries := exampleSummaryRuns(t, runs[2])
	return setup(t, func(c *api.Config, b *apicontract.Bindings) {
		c.Runtime.Now = testNow
		if token := os.Getenv("OBERTH_UI_TOKEN"); token != "" {
			c.Auth = exampleAuth{Authenticator: c.Auth, token: token}
		}
		b.RunList.Handler = exampleRunList(runs)
		b.RunHoldStats.Handler = &fake.Handler[apicontract.RunHoldStatsArgs, apicontract.RunHoldStats]{Value: apicontract.RunHoldStats{AssistStats: exampleProductionStats()}}
		b.RunGet.Handler = exampleRunGet(append(slices.Clone(runs), logPaneRuns(runs[1])...), parallel, summaries)
		b.RepoList.Handler = apicontract.HandlerFunc[apicontract.RepoListArgs, apicontract.RepoPage](func(_ context.Context, _ apicontract.Caller, q apicontract.RepoListArgs) (apicontract.Call[apicontract.RepoPage], error) {
			return func(context.Context) (apicontract.RepoPage, error) {
				rows := exampleRepositories(runs, at)
				rows = slices.DeleteFunc(rows, func(r apicontract.Repository) bool {
					return (q.Archived != "include" && q.Archived != "only" && r.Archived) || (q.Archived == "only" && !r.Archived)
				})
				if q.Repo != "" {
					rows = slices.DeleteFunc(rows, func(r apicontract.Repository) bool {
						return r.Repo != q.Repo && (strings.Contains(q.Repo, "/") || !strings.HasSuffix(r.Repo, "/"+q.Repo))
					})
				}
				return apicontract.RepoPage{Repositories: rows, Upstreams: []apicontract.Upstream{{Name: "origin"}, {Name: "mirror"}, {Name: "empty"}}}, nil
			}, nil
		})
		logs := rotationLogExamples(t)
		b.RunLogs.Handler = logs
		c.Views.ContainerLog.Handler = apicontract.HandlerFunc[apicontract.ContainerArgs, apicontract.LogResult](func(ctx context.Context, caller apicontract.Caller, q apicontract.ContainerArgs) (apicontract.Call[apicontract.LogResult], error) {
			if strings.HasPrefix(q.ID, "2342000") {
				return func(context.Context) (apicontract.LogResult, error) {
					return logPaneOutput(apicontract.RunLogsArgs{ID: q.ID, NodeID: q.NodeID, Container: q.Container, ByteOffset: q.ByteOffset}), nil
				}, nil
			}
			return logs.Prepare(ctx, caller, apicontract.RunLogsArgs{ID: q.ID, NodeID: q.NodeID, Container: q.Container, Raw: q.Raw, Tail: q.Tail, Limit: q.Limit, Offset: q.Offset, ByteOffset: q.ByteOffset, Pattern: q.Pattern, Context: q.Context})
		})
		b.RunRerun.Handler = &fake.Handler[apicontract.RunRerunArgs, apicontract.Receipt]{Value: apicontract.Receipt{ID: "55555555"}}
		refused := publicerr.New(publicerr.Conflict, "This run cannot be cancelled.", "Read the current run.", nil)
		refused.Detail = "complete server detail"
		b.RunCancel.Handler = &fake.Handler[apicontract.RunCancelArgs, apicontract.Receipt]{Error: refused}
		b.RunHoldList.Handler = exampleHoldList(end)
		b.EventsWait.Handler = apicontract.HandlerFunc[apicontract.EventsWaitArgs, apicontract.EventResult](func(_ context.Context, _ apicontract.Caller, _ apicontract.EventsWaitArgs) (apicontract.Call[apicontract.EventResult], error) {
			return func(ctx context.Context) (apicontract.EventResult, error) {
				<-ctx.Done()
				return apicontract.EventResult{TimedOut: true}, ctx.Err()
			}, nil
		})
		if os.Getenv("OBERTH_UI_EVENTS") != "" {
			b.EventsWait.Handler = exampleEventsEverySecond(runs[2].ID)
		}
		issue := model.Issue{Priority: model.IssueMedium, ID: 42, Title: "Flaky test in pkg/check", Body: "The check sometimes returns a different status.\n\nExpected: status 200.\nObserved: status 500.\n\nReproduce with the authored test command, then inspect its complete output.", State: model.IssueOpen, Kind: model.IssueManual, Upstream: "origin", Repo: runs[0].Repo, Branch: runs[1].Ref, Occurrences: 4, CreatedAt: at, UpdatedAt: end, Lock: &model.IssueLock{Owner: "editor", ExpiresAt: browserNow().Add(5 * time.Minute)}}
		issue.Activity = []model.IssueActivity{{Time: at, Kind: "holder", Summary: "Holder: editor", Actor: "editor"}, {Time: at, Kind: "run", Summary: "branch CI", Status: "failed", Actor: "worker", RunID: runs[1].ID}, {Time: end, Kind: "mcp", Summary: "last call", Status: "online", Actor: "editor", Calls: 8}}
		issue.Imported = &model.IssueImportSource{SetSHA256: strings.Repeat("a", 64), Count: 1}
		issue.Author, issue.Closer = "source author", "source closer"
		issue.SourceClosedAt = new(at.Add(-time.Hour))
		issue.History = []model.IssueHistory{
			{Kind: "append", At: at, Author: "first source editor", Text: "First continued text <script>plain source</script>"},
			{Kind: "comment", At: at.Add(-time.Hour), Author: "second source editor", Text: "Second source entry"},
		}
		issues := exampleIssueStore()
		b.IssueGet.Handler = exampleImportedIssue(issue, issues)
		b.IssueList.Handler = exampleIssueView(issues)
		b.IssueUpdate.Handler = exampleIssueUpdate(issues)
		c.Views.Issues.Handler = exampleIssueView(issues)
		c.Views.Counts.Handler = exampleRunCounts(runs)
		b.SystemStatus.Handler = &fake.Handler[apicontract.SystemStatusArgs, apicontract.SystemStatus]{Value: exampleSettingsStatus()}
		c.Views.Containers.Handler = &fake.Handler[apicontract.IDArgs, apicontract.ContainerPage]{Value: logPaneContainers()}
	})
}

// exampleRepositories shapes the repository list as the server stores it: full
// refs, a latest run from an earlier day on a branch of ordinary length, and
// an empty mirror without runs.
func exampleRepositories(runs []apicontract.RunRecord, at time.Time) []apicontract.Repository {
	api, web := runs[1].RunSummary, runs[2].RunSummary
	api.Ref, api.Status, api.CreatedAt = "refs/heads/main", stepmodel.RunPassed, at.Add(-24*time.Hour)
	web.Ref, web.Status, web.DisplayReason = "refs/heads/main", stepmodel.RunPassed, "assisted; not evidence"
	apiMarks, webMarks := exampleMarks(at.Add(-23*time.Hour), "pfpppcfppppfrppppqfp"), exampleMarks(at, "ppapa")
	api.ID, web.ID = apiMarks[len(apiMarks)-1].ID, webMarks[len(webMarks)-1].ID
	web.CreatedAt = webMarks[len(webMarks)-1].CreatedAt
	return []apicontract.Repository{
		{Repo: runs[0].Repo, DefaultBranch: "refs/heads/main", BranchCount: new(3), LatestRun: &api, RecentRuns: apiMarks},
		{Repo: runs[2].Repo, DefaultBranch: "refs/heads/main", BranchCount: new(1), LatestRun: &web, RecentRuns: webMarks},
		{Repo: runs[3].Repo, DefaultBranch: "refs/heads/main", BranchCount: new(0), DisplayReason: "no branches synced"},
		{Repo: "origin/team/archived", DisplayReason: "no default branch run", Archived: true, DefaultBranch: "refs/heads/main", BranchCount: new(1)},
	}
}

// exampleMarks spells a repository strip oldest first, one letter per run:
// p passed, f failed, r running, q queued, c cancelled, a a pass that is not
// evidence.
func exampleMarks(at time.Time, spelled string) []stateport.RunMark {
	statuses := map[rune]stepmodel.RunStatus{'p': stepmodel.RunPassed, 'a': stepmodel.RunPassed, 'f': stepmodel.RunFailed, 'r': stepmodel.RunRunning, 'q': stepmodel.RunQueued, 'c': stepmodel.RunCancelled}
	marks := []stateport.RunMark{}
	for i, letter := range spelled {
		mark := stateport.RunMark{ID: fmt.Sprintf("%032x", 0x7700+i), Status: statuses[letter], Ref: "refs/heads/main", CreatedAt: at.Add(time.Duration(i-len(spelled)) * time.Hour)}
		if letter == 'a' {
			mark.DisplayReason = "assisted; not evidence"
		}
		marks = append(marks, mark)
	}
	return marks
}

type exampleAuth struct {
	api.Authenticator
	token string
}

func (a exampleAuth) Bearer(ctx context.Context, token string) (apicontract.Caller, error) {
	if token == a.token {
		token = "valid"
	}
	return a.Authenticator.Bearer(ctx, token)
}

func exampleHoldList(at time.Time) apicontract.HandlerFunc[apicontract.RunHoldListArgs, apicontract.HoldPage] {
	return func(_ context.Context, _ apicontract.Caller, q apicontract.RunHoldListArgs) (apicontract.Call[apicontract.HoldPage], error) {
		return func(context.Context) (apicontract.HoldPage, error) {
			rows := []model.LiveHold{}
			if strings.HasPrefix(q.ID, "23420001") {
				rows = append(rows, logPaneHold(q.ID))
			}
			if strings.HasPrefix(q.ID, "33333333") || strings.HasPrefix(q.ID, "22222222") {
				rows = append(rows, model.LiveHold{HeldNotice: model.HeldNotice{RunID: q.ID, Step: "x-test", NodeID: "attempt-two", PodUID: "pod-uid", HeldSince: at.Add(-time.Hour), SecondsAfterOpen: 1200}, PodName: logPanePod, RemainingMS: 600000, AvailabilityUnknown: strings.HasPrefix(q.ID, "22222222")})
			}
			return apicontract.HoldPage{Holds: rows}, nil
		}, nil
	}
}

// exampleRunList uses the same facet selector as the durable store.
func exampleRunList(runs []apicontract.RunRecord) apicontract.HandlerFunc[apicontract.RunListArgs, apicontract.RunPage] {
	return func(_ context.Context, c apicontract.Caller, q apicontract.RunListArgs) (apicontract.Call[apicontract.RunPage], error) {
		return func(context.Context) (apicontract.RunPage, error) { return exampleRunPage(runs, c, q), nil }, nil
	}
}

func exampleRunPage(runs []apicontract.RunRecord, c apicontract.Caller, q apicontract.RunListArgs) apicontract.RunPage {
	if q.Latest {
		runs = exampleLatestRuns(runs)
	}
	limit := q.Limit
	if limit == 0 {
		limit = 50
	}
	todayStart := c.WebRunTodayStart
	if q.View == "failed-today" || q.View == "passed-today" {
		todayStart = q.Since
	}
	since, _ := time.Parse(time.RFC3339Nano, todayStart)
	view := q.View
	if q.Held {
		view = "held"
	}
	filter := stateport.RunListFilter{RunFilter: stateport.RunFilter{Limit: limit, Newer: q.After != ""}, View: view,
		Branch: q.Branch, Agent: q.Agent, Words: q.Query, TodaySince: since}
	if len(q.Repo) > 0 {
		filter.SelectedRepos = q.Repo
	}
	candidates, matches, cursor := exampleRunCandidates(runs, q)
	if cursor == 0 {
		filter.Newer = false
	}
	ids, facet := filter.SelectRunList(candidates, cursor, matches, func(run stateport.Run) bool {
		return exampleRunHeld(apicontract.RunRecord{RunSummary: run.RunSummary})
	})
	page := apicontract.RunPage{Runs: []apicontract.RunRecord{}, Counts: facet.Counts, Suggestions: facet.Suggestions, Total: facet.Total, Offset: facet.Offset}
	for _, id := range ids {
		run := runs[int64(len(runs))-id]
		run.Held = exampleRunHeld(run)
		page.Runs = append(page.Runs, run)
	}
	if n := len(page.Runs); n > 0 {
		if page.Offset > 0 {
			page.NextAfter = page.Runs[0].ID
		}
		if page.Offset+n < page.Total {
			page.NextCursor = page.Runs[n-1].ID
		}
	}
	return page
}

func exampleRunCandidates(runs []apicontract.RunRecord, q apicontract.RunListArgs) ([]stateport.RunListCandidate, map[int64]bool, int64) {
	scope := q
	scope.Repo = nil
	if q.View == "failed-today" || q.View == "passed-today" {
		scope.Since = ""
	}
	since, _ := time.Parse(time.RFC3339Nano, scope.Since)
	candidates := []stateport.RunListCandidate{}
	matches := map[int64]bool{}
	var cursor int64
	for i, run := range runs {
		if !exampleRunScope(run, scope) || !since.IsZero() && run.CreatedAt.Before(since) {
			continue
		}
		sequence := int64(len(runs) - i)
		if run.ID == q.Before || run.ID == q.After {
			cursor = sequence
		}
		commit := ""
		if run.CommitSHA != nil {
			commit = *run.CommitSHA
		}
		candidates = append(candidates, stateport.RunListCandidate{Sequence: sequence,
			RunListMetadata: stateport.RunListMetadata{ID: run.ID, Repo: run.Repo, Ref: run.Ref, CommitSHA: commit, Status: run.Status, FinishedAt: run.FinishedAt},
			RunListOrigin:   stateport.RunListOrigin{Actor: run.Actor}})
		matches[sequence] = model.ListWordsMatch(q.Query, run.ID, commit, run.Repo, run.Ref, run.DisplayReason, run.Detail)
	}
	return candidates, matches, cursor
}

// exampleEventsEverySecond answers like a busy server: the running run emits
// one event a second; a wait returns at once when events are pending, else at
// the next event or at its timeout.
func exampleEventsEverySecond(runID string) apicontract.HandlerFunc[apicontract.EventsWaitArgs, apicontract.EventResult] {
	var ticks atomic.Int64
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for range ticker.C {
			ticks.Add(1)
		}
	}()
	page := func(after, latest int64) model.EventPage {
		page := model.EventPage{NextAfterID: latest, LatestID: latest}
		for id := after + 1; id <= latest; id++ {
			page.Events = append(page.Events, model.AgentEvent{ID: id, Kind: "run.step", At: testNow(), RunID: runID, Summary: "step changed"})
		}
		return page
	}
	return func(_ context.Context, _ apicontract.Caller, q apicontract.EventsWaitArgs) (apicontract.Call[apicontract.EventResult], error) {
		return func(ctx context.Context) (apicontract.EventResult, error) {
			after := ticks.Load()
			if q.AfterID != nil {
				after = *q.AfterID
			}
			timeout := time.After(time.Duration(max(q.TimeoutS, 1)) * time.Second)
			for ticks.Load() <= after {
				select {
				case <-ctx.Done():
					return apicontract.EventResult{TimedOut: true}, ctx.Err()
				case <-timeout:
					return apicontract.EventResult{EventPage: page(after, after), TimedOut: true}, nil
				case <-time.After(50 * time.Millisecond):
				}
			}
			return apicontract.EventResult{EventPage: page(after, ticks.Load())}, nil
		}, nil
	}
}

// exampleImportedIssue serves #42-#46 as imported and native examples and the
// other listed issues with a short body.
func exampleImportedIssue(issue model.Issue, listed *storefake.Runs) apicontract.HandlerFunc[apicontract.IssueGetArgs, model.Issue] {
	return func(ctx context.Context, _ apicontract.Caller, q apicontract.IssueGetArgs) (apicontract.Call[model.Issue], error) {
		v := issue.Clone()
		if q.ID < 42 || q.ID > 46 {
			var err error
			v, err = listed.Issue(ctx, q.ID)
			if err != nil {
				return nil, err
			}
			v.Body = "Seen on the default branch.\nThe step log names the failing command."
		}
		if q.ID == 45 || q.ID == 46 {
			v.ID, v.Title, v.Body = q.ID, "Native issue", "null"
			v.Occurrences = q.ID - 44
			v.Imported, v.History, v.SourceClosedAt = nil, nil, nil
			v.Author, v.Closer = "", ""
		}
		if q.ID == 43 || q.ID == 44 {
			v.ID = q.ID
			v.Closer = ""
		}
		if q.ID == 43 {
			v.SourceClosedAt = nil
		}
		v.View = v.WorkspaceView(browserNow())
		return func(context.Context) (model.Issue, error) { return v, nil }, nil
	}
}

func TestUIExampleRepositoryArchiveDiscovery(t *testing.T) {
	f := uiExample(t)
	for _, q := range []struct {
		query string
		count int
	}{{"", 3}, {"&archived=include", 4}, {"&archived=only", 1}} {
		request := httptest.NewRequest("GET", "/api/repos?names_only=true"+q.query, nil)
		request.Header.Set("Authorization", "Bearer valid")
		response := httptest.NewRecorder()
		f.server.Handler().ServeHTTP(response, modernRequest(request))
		var page apicontract.RepoPage
		if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil {
			t.Fatal(err, response.Body.String())
		}
		if response.Code != 200 || len(page.Repositories) != q.count {
			t.Fatal(q, response.Code, page)
		}
		for _, repo := range page.Repositories {
			if q.query == "&archived=only" && !repo.Archived {
				t.Fatal(repo)
			}
		}
	}
}
