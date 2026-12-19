package client

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
)

func TestChannelResumesAfterRestartWithUnreadDiagnostics(t *testing.T) {
	synctest.Test(t, testChannelResumesWithUnreadDiagnostics)
}

func testChannelResumesWithUnreadDiagnostics(t *testing.T) {
	lost, waiting := make(chan struct{}), make(chan struct{})
	j := &channelJournal{t: t}
	j.appendEvent(1)
	now := time.Now //nolint:forbidigo // synctest supplies this clock.
	transport := &lostChannelStream{t: t, journal: j, lost: lost, waiting: waiting, now: now}
	cfg := bridgeProfile(t, transport)
	cfg.Channel = true
	cfg.Config.Now, cfg.Config.Wait = now, nil
	reader, diagnostic := io.Pipe()
	defer reader.Close()
	defer diagnostic.Close()
	cfg.Diagnostic = diagnostic
	p := startChannelPeer(t, cfg)
	assertLiveChannelEvent(t, p.frame(), 1)
	<-waiting
	j.appendEvent(2)
	j.appendEvent(3)
	transport.restart = now()
	close(lost)
	time.Sleep(10 * time.Second) //nolint:forbidigo // synctest advances simulated reconnect time.
	synctest.Wait()
	// Catch-up can read the retained journal even if the standing read is stuck.
	for _, id := range []int{2, 3} {
		select {
		case frame := <-p.frames:
			assertLiveChannelEvent(t, frame, id)
		default:
			recoverChannelFacts(t, p, 1, []string{"2", "3"})
			t.Fatalf("event %d was available to catch-up but the standing read did not resume", id)
		}
	}
}

type lostChannelStream struct {
	t             *testing.T
	journal       *channelJournal
	lost, waiting chan struct{}
	restart       time.Time
	now           func() time.Time
}

func (s *lostChannelStream) RoundTrip(r *http.Request) (*http.Response, error) {
	req := readBridgeRequest(r)
	if req.Method == apicontract.SessionEndMethod {
		return protocolResponse(r, http.StatusAccepted, nil), nil
	}
	var params struct{ Arguments apicontract.EventsWaitArgs }
	if err := json.Unmarshal(req.Params, &params); err != nil {
		s.t.Error(err)
		return nil, err
	}
	q := params.Arguments
	if q.Snapshot && q.AfterID == nil {
		return channelTestResult(r, req, apicontract.EventResult{}), nil
	}
	if !q.Snapshot && *q.AfterID == 1 {
		s.waitForRestart()
		if s.now().Sub(s.restart) < 6*time.Second {
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(": keepalive\n\n")), Request: r}, nil
		}
	}
	page := s.journal.page(q)
	if !q.Snapshot && len(page.Events) == 0 {
		<-r.Context().Done()
		return nil, r.Context().Err()
	}
	return channelTestResult(r, req, apicontract.EventResult{EventPage: page}), nil
}

func (s *lostChannelStream) waitForRestart() {
	select {
	case <-s.waiting:
	default:
		close(s.waiting)
	}
	<-s.lost
}

func assertLiveChannelEvent(t *testing.T, data []byte, id int) {
	t.Helper()
	var frame struct {
		Method string
		Params channelNotice
	}
	if err := json.Unmarshal(data, &frame); err != nil || frame.Method != "notifications/claude/channel" || frame.Params.Meta["event_id"] != strconv.Itoa(id) || frame.Params.Meta["sequence"] != strconv.Itoa(id) {
		t.Fatalf("wanted event and sequence %d, got %s (%v)", id, data, err)
	}
}

func TestChannelFirstStartWithDiagnostics(t *testing.T) {
	for _, mode := range []string{"drained", "unread"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { checkChannelFirstStartWithDiagnostics(t, mode) })
		})
	}
}

func checkChannelFirstStartWithDiagnostics(t *testing.T, mode string) {
	t.Helper()
	cfg, arrive := firstChannelStartConfig(t)
	var diagnostic bytes.Buffer
	cfg.Diagnostic = &diagnostic
	if mode == "unread" {
		r, w := io.Pipe()
		defer r.Close()
		defer w.Close()
		cfg.Diagnostic = w
	}
	p := startChannelPeer(t, cfg)
	synctest.Wait()
	arrive()
	synctest.Wait()
	select {
	case frame := <-p.frames:
		checkFirstLiveChannelEvent(t, frame)
	default:
		recoverChannelFacts(t, p, 1, []string{"2"})
		t.Fatal("event 2 was available to catch-up but startup never began pushing")
	}
	if mode == "drained" && diagnostic.String() != "Channel history through event 1 skipped\n" {
		t.Fatalf("missing skipped-history line: %q", diagnostic.String())
	}
}

func firstChannelStartConfig(t *testing.T) (BridgeConfig, func()) {
	t.Helper()
	journal := &channelJournal{t: t}
	journal.appendEvent(1)
	snapshot, arrival := make(chan struct{}), make(chan struct{})
	cfg := bridgeProfile(t, roundTrip(func(r *http.Request) (*http.Response, error) {
		req := readBridgeRequest(r)
		if req.Method == apicontract.SessionEndMethod {
			return protocolResponse(r, http.StatusAccepted, nil), nil
		}
		var params struct{ Arguments apicontract.EventsWaitArgs }
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return nil, err
		}
		q := params.Arguments
		if !q.Snapshot {
			select {
			case <-arrival:
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
		}
		page := journal.page(q)
		if q.Snapshot && q.AfterID == nil {
			close(snapshot)
		}
		if !q.Snapshot && len(page.Events) == 0 {
			<-r.Context().Done()
			return nil, r.Context().Err()
		}
		return channelTestResult(r, req, apicontract.EventResult{EventPage: page}), nil
	}))
	cfg.Channel = true
	return cfg, func() {
		<-snapshot
		journal.appendEvent(2)
		close(arrival)
	}
}

func checkFirstLiveChannelEvent(t *testing.T, data []byte) {
	t.Helper()
	var frame struct {
		Method string
		Params channelNotice
	}
	if err := json.Unmarshal(data, &frame); err != nil || frame.Method != "notifications/claude/channel" ||
		frame.Params.Meta["event_id"] != "2" || frame.Params.Meta["sequence"] != "1" {
		t.Fatalf("wanted first push of event 2, got %s (%v)", data, err)
	}
}
