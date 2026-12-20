package argojob

import (
	"context"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
)

// run_get reads log usage beside the footer; this harness keeps no logs.
func (noticeReadLogs) Usage(context.Context, stateport.Run) (logcontract.Usage, error) {
	return logcontract.Usage{}, nil
}

// Claim, hold list and the log footer tell one deadline, the one that applies
// now, for an unopened and an opened hold (#2578).
func TestHoldAnswersTellTheDeadlineThatAppliesNow(t *testing.T) {
	for _, paused := range []bool{false, true} {
		t.Run(map[bool]string{false: "running", true: "server wait"}[paused], func(t *testing.T) {
			checkHoldAnswerDeadlines(t, paused)
		})
	}
}

func checkHoldAnswerDeadlines(t *testing.T, paused bool) {
	t.Helper()
	o, clock := noticeOwner(t, 1800, int(admissioncontract.DefaultHoldNoticeTTL/time.Second))
	svc, _, caller := noticeReadService(t, o, clock)
	notice := clock.Now().Add(5 * time.Minute)
	recordNoticeDeadline(t, svc, answeredHold(t, svc, caller, notice), notice)
	if got := footer(t, svc, caller); got != "5m left to pick up" {
		t.Fatal("unopened footer", got)
	}
	if paused {
		// A server wait stops the notice clock; an open still grants 30 min.
		o.mu.Lock()
		o.waitLocked(true)
		o.unlock()
	}
	clock.advance(time.Minute)
	opened := clock.Now().Add(15 * time.Minute)
	if end := claimEstimate(t, svc, caller, 900); !end.Equal(opened) {
		t.Fatal("claim answered another deadline", end, opened)
	}
	answeredHold(t, svc, caller, opened)
	if paused {
		return
	}
	if got := footer(t, svc, caller); got != "15m left" {
		t.Fatal("opened footer", got)
	}
	clock.advance(10 * time.Minute)
	renewed := clock.Now().Add(20 * time.Minute)
	if end := claimEstimate(t, svc, caller, 1200); !end.Equal(renewed) {
		t.Fatal("second claim did not move the deadline", end, renewed)
	}
	answeredHold(t, svc, caller, renewed)
}

// Log reads leave the notice deadline in the footer.
func TestHeldLogFooterTellsTheNoticeDeadline(t *testing.T) {
	o, clock := noticeOwner(t, 1800, int(admissioncontract.DefaultHoldNoticeTTL/time.Second))
	svc, _, caller := noticeReadService(t, o, clock)
	notice := clock.Now().Add(5 * time.Minute)
	recordNoticeDeadline(t, svc, answeredHold(t, svc, caller, notice), notice)
	clock.advance(2 * time.Minute)
	call, err := svc.PrepareRunLogs(t.Context(), caller, apicontract.RunLogsArgs{ID: "abcdef01", Step: "build"})
	if _, err = execute(t, call, err); err != nil {
		t.Fatal(err)
	}
	answeredHold(t, svc, caller, notice)
	if got := footer(t, svc, caller); got != "3m left to pick up" {
		t.Fatal("log footer lost the notice countdown", got)
	}
}

// The executor reports the first observation as run.held with its deadline then.
func recordNoticeDeadline(t *testing.T, svc *service.Service, h model.LiveHold, deadline time.Time) {
	t.Helper()
	n := h.Notice()
	n.HoldDeadline = deadline
	if err := svc.Held(t.Context(), n); err != nil {
		t.Fatal(err)
	}
}

// answeredHold requires every time a hold row states to be the one deadline.
func answeredHold(t *testing.T, svc *service.Service, caller apicontract.Caller, want time.Time) model.LiveHold {
	t.Helper()
	call, err := svc.PrepareRunHoldList(t.Context(), caller, apicontract.RunHoldListArgs{ID: "abcdef01"})
	page, err := execute(t, call, err)
	if err != nil || len(page.Holds) != 1 {
		t.Fatal(page, err)
	}
	h := page.Holds[0]
	for name, at := range map[string]time.Time{"end": h.End, "open_by": h.OpenBy, "hold_deadline": h.HoldDeadline} {
		if !at.IsZero() && !at.Equal(want) {
			t.Fatalf("hold list %s = %s; want the one deadline %s: %+v", name, at, want, h)
		}
	}
	if !h.End.Equal(want) {
		t.Fatal("hold list lost its deadline", h)
	}
	return h
}

func footer(t *testing.T, svc *service.Service, caller apicontract.Caller) string {
	t.Helper()
	call, err := svc.PrepareRunGet(t.Context(), caller, apicontract.RunGetArgs{ID: "abcdef01"})
	run, err := execute(t, call, err)
	if err != nil || run.Next == nil {
		t.Fatal(run, err)
	}
	return run.Next.Message
}

func claimEstimate(t *testing.T, svc *service.Service, caller apicontract.Caller, seconds int64) time.Time {
	t.Helper()
	call, err := svc.PrepareRunHoldClaim(t.Context(), caller, apicontract.RunHoldClaimArgs{ID: "abcdef01", Step: "build", HoldGeneration: 1, ExpectS: &seconds})
	out, err := execute(t, call, err)
	if err != nil {
		t.Fatal("claim within what the hold grants was refused", seconds, err)
	}
	return out.End
}

// A claim takes any estimate. The answer and the record both show the end that
// the hold really grants.
func TestClaimShortensAnEstimateBeyondTheHold(t *testing.T) {
	for name, tc := range map[string]struct {
		native  time.Duration
		seconds int64
		want    time.Duration
	}{
		"one second over": {seconds: 1801, want: 30 * time.Minute},
		"far over":        {seconds: math.MaxInt64, want: 30 * time.Minute},
		"native deadline": {native: 10 * time.Minute, seconds: 1800, want: 10 * time.Minute},
		"zero":            {seconds: 0, want: 0},
	} {
		t.Run(name, func(t *testing.T) {
			o, clock := noticeOwner(t, 1800, int(admissioncontract.DefaultHoldNoticeTTL/time.Second))
			svc, _, caller := noticeReadService(t, o, clock)
			if tc.native > 0 {
				o.mu.Lock()
				o.nativeDeadline = clock.Now().Add(tc.native)
				o.unlock()
			}
			want := clock.Now().Add(tc.want)
			end := claimEstimate(t, svc, caller, tc.seconds)
			if tc.want > 0 && !end.Equal(want) {
				t.Fatal("the answer shows another end", end, want)
			}
			call, err := svc.PrepareRunHoldList(t.Context(), caller, apicontract.RunHoldListArgs{ID: "abcdef01"})
			page, err := execute(t, call, err)
			if err != nil || len(page.Holds) != 1 || len(page.Holds[0].Participants) != 1 {
				t.Fatal(page, err)
			}
			if p := page.Holds[0].Participants[0]; p.ExpectedAt == nil || !p.ExpectedAt.Equal(want) || *p.ExpectS != int64(tc.want/time.Second) {
				t.Fatal("the record keeps an end the hold does not grant", p.ExpectedAt, want)
			}
		})
	}
}

func execute[T any](t *testing.T, call apicontract.Call[T], err error) (T, error) {
	t.Helper()
	if err != nil {
		var zero T
		return zero, err
	}
	return call(t.Context())
}

// A status reply tells what an open grants: the assist window within the cap,
// and after the open the same as the time left.
func TestHoldStatusTellsWhatAnOpenGrants(t *testing.T) {
	o, clock := noticeOwner(t, 1800, int(admissioncontract.DefaultHoldNoticeTTL/time.Second))
	if got := reportedFrame(o); got.OpenedMS != 1800000 || got.RemainingMS != 300000 {
		t.Fatal("unopened hold misreports its open", got)
	}
	o.mu.Lock()
	o.nativeDeadline = clock.Now().Add(10 * time.Minute)
	o.unlock()
	if got := reportedFrame(o); got.OpenedMS != 600000 {
		t.Fatal("open exceeds the native deadline", got)
	}
	o.mu.Lock()
	o.nativeDeadline = time.Time{}
	f := o.pickupLocked(holdRequest{Op: "pickup", OperationID: "claim"}, holdFrame{})
	o.unlock()
	clock.advance(time.Minute)
	if got := reportedFrame(o); f.OpenedMS != 1800000 || got.OpenedMS != got.RemainingMS || got.RemainingMS != 1740000 {
		t.Fatal("opened hold reports another grant", f, got)
	}
}

func reportedFrame(o *holdOwner) holdFrame {
	o.mu.Lock()
	defer o.unlock()
	return o.statusFrame("status")
}

func TestHoldClaimEstimateSetsAndMovesExpiry(t *testing.T) {
	o, clock := noticeOwner(t, 1800, 300)
	claim := func(seconds int64, want time.Duration) {
		t.Helper()
		_, f, _, _ := o.admit(t.Context(), holdRequest{
			Version: holdProtocol, UID: "uid", Op: "pickup", Generation: 1,
			OperationID: "claim", ExpectS: &seconds,
		})
		if f.Type != "held" || !f.OpenBy.Equal(clock.Now().Add(want)) {
			t.Fatalf("claim %ds should end in %s, got %+v", seconds, want, f)
		}
	}
	claim(30, 30*time.Second)
	clock.advance(15 * time.Second)
	claim(60, time.Minute)
	clock.advance(59 * time.Second)
	if o.expire() {
		t.Fatal("the old claim expired the hold")
	}
	clock.advance(time.Second)
	if !o.expire() {
		t.Fatal("the claimed hold did not expire")
	}
}

func estimateClaim(seconds int64) holdRequest {
	return holdRequest{
		Version: holdProtocol, UID: "uid", Op: "pickup", Generation: 1,
		OperationID: "claim", ExpectS: &seconds,
	}
}

// Work after an estimated claim restores the full window, once.
func TestWorkAfterEstimateRestoresAssistWindow(t *testing.T) {
	for _, op := range []string{"pickup", "exec", "preview", "capture", "apply", "stage-commit", "rerun"} {
		t.Run(op, func(t *testing.T) {
			o, clock := noticeOwner(t, 1800, 300)
			o.admit(t.Context(), estimateClaim(30))
			clock.advance(20 * time.Second)
			work := holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, OperationID: "work", Op: op}
			switch op {
			case "exec":
				work.Argv = []string{"true"}
			case "stage-commit":
				work.FixSHA = strings.Repeat("a", 40)
			}
			opened := clock.Now().Add(30 * time.Minute)
			for range 2 {
				o.mu.Lock()
				_ = o.replyLocked(work)
				o.unlock()
				if f := reportedFrame(o); !f.OpenBy.Equal(opened) || f.ClockReason != "assist window" {
					t.Fatalf("%s left the hold ending at %s, want %s", op, f.OpenBy, opened)
				}
				clock.advance(time.Minute)
			}
			if o.expire() {
				t.Fatal("the estimate ended a hold that was worked on")
			}
		})
	}
}

// A short claim answers the real end while a command runs, and the command lives.
func TestEstimateNeverCutsRunningExec(t *testing.T) {
	o, clock := noticeOwner(t, 1800, 300)
	o.runtime.start = startInspection
	child, f, _, _ := o.admit(t.Context(), holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, OperationID: "work", Op: "exec", Argv: []string{"sleep", "60"}, TimeoutMS: 600000})
	if child == nil {
		t.Fatal("exec refused", f)
	}
	opened := clock.Now().Add(30 * time.Minute)
	if _, f, _, _ = o.admit(t.Context(), estimateClaim(30)); f.Type != "held" || !f.OpenBy.Equal(opened) {
		t.Fatal("claim answered an end that cuts the running exec", f)
	}
	clock.advance(time.Minute)
	if o.expire() {
		t.Fatal("the estimate ended the hold under a running exec")
	}
	select {
	case <-child.stopped:
		t.Fatal("the estimate stopped the running exec")
	default:
	}
	o.finishInspection(t.Context(), child, holdFrame{})
	<-child.done
	if _, f, _, _ = o.admit(t.Context(), estimateClaim(30)); !f.OpenBy.Equal(clock.Now().Add(30 * time.Second)) {
		t.Fatal("a claim after the exec did not set the end", f)
	}
}

func TestHoldClaimEstimateRespectsWindowBounds(t *testing.T) {
	for _, tt := range []struct {
		name      string
		seconds   int64
		cap, want time.Duration
	}{
		{"minimum", 0, 0, time.Second},
		{"configured maximum", 86400, 0, 30 * time.Minute},
		{"native maximum", 86400, 6 * time.Minute, 6 * time.Minute},
	} {
		t.Run(tt.name, func(t *testing.T) {
			o, clock := noticeOwner(t, 1800, 300)
			if tt.cap != 0 {
				o.nativeDeadline = clock.Now().Add(tt.cap)
			}
			_, f, _, _ := o.admit(t.Context(), holdRequest{
				Version: holdProtocol, UID: "uid", Op: "pickup", Generation: 1,
				OperationID: "claim", ExpectS: &tt.seconds,
			})
			if f.Type != "held" || !f.OpenBy.Equal(clock.Now().Add(tt.want)) {
				t.Fatalf("want end in %s, got %+v", tt.want, f)
			}
		})
	}
}
