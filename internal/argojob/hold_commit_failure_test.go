package argojob

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestCommitResumeRefusalLogsTargetAndStage(t *testing.T) {
	var logs bytes.Buffer
	e := newTestExecutor(t, Config{Logger: slog.New(slog.NewJSONHandler(&logs, nil))})
	q := HoldResumeRequest{Binding: nativebinding.RunBinding{RunID: "invented-run"}, Hold: model.LiveHold{HeldNotice: model.HeldNotice{Step: "verify"}}, CommitDispatch: func(context.Context, stateport.AssistCycleChange) error { return nil }}
	if e.HoldResume(t.Context(), q) == nil {
		t.Fatal("invalid generation accepted")
	}
	var entry map[string]any
	if err := json.Unmarshal(logs.Bytes(), &entry); err != nil {
		t.Fatal("refusal was not logged", logs.String(), err)
	}
	for key, want := range map[string]string{"msg": "commit resume refused", "run": "invented-run", "step": "verify", "stage": "preflight"} {
		if entry[key] != want {
			t.Fatal(key, entry)
		}
	}
	if entry["cause"] == nil || entry["cause"] == "" {
		t.Fatal("missing cause", entry)
	}
}

type failedCommitArchive struct {
	*bytes.Reader
	readErr, seekErr error
}

func (r failedCommitArchive) Read(p []byte) (int, error) {
	if r.readErr != nil {
		return 0, r.readErr
	}
	return r.Reader.Read(p)
}
func (r failedCommitArchive) Seek(offset int64, whence int) (int64, error) {
	if r.seekErr != nil {
		return 0, r.seekErr
	}
	return r.Reader.Seek(offset, whence)
}

func TestCommitArchiveRefusalStages(t *testing.T) {
	for _, tc := range []struct {
		name, stage, cause string
		body               io.Reader
	}{
		{"stream", "archive-seeker", "archive is not seekable", io.LimitReader(strings.NewReader("x"), 1)},
		{"empty", "archive-size", "archive bytes 0 outside", bytes.NewReader(nil)},
		{"cancel", "archive-read", context.Canceled.Error(), failedCommitArchive{Reader: bytes.NewReader(nil), readErr: context.Canceled}},
		{"deadline", "archive-read", context.DeadlineExceeded.Error(), failedCommitArchive{Reader: bytes.NewReader(nil), readErr: context.DeadlineExceeded}},
		{"rewind", "archive-rewind", "fixture rewind failed", failedCommitArchive{Reader: bytes.NewReader([]byte("archive")), seekErr: errors.New("fixture rewind failed")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := commitArchivePayload(t.Context(), tc.body, nil)
			if err == nil {
				t.Fatal("invalid archive accepted")
			}
			assertCommitDiagnostic(t, tc.stage, tc.cause, err)
		})
	}
}

func TestCommitSourceOpenRefusalDiagnostic(t *testing.T) {
	e := newTestExecutor(t, Config{AssistSource: func(context.Context, sourcecontract.Binding) (io.ReadCloser, map[string]int64, error) {
		return nil, nil, errors.New("fixture source failed")
	}})
	err := e.stageHeldCommit(t.Context(), HoldResumeRequest{}, heldCommitStage{})
	assertCommitDiagnostic(t, "archive-open", "fixture source failed", err)
}

func assertCommitDiagnostic(t *testing.T, stage, cause string, err error) {
	t.Helper()
	var logs bytes.Buffer
	e := newTestExecutor(t, Config{Logger: slog.New(slog.NewJSONHandler(&logs, nil))})
	result := e.commitResumeRefusal(t.Context(), HoldResumeRequest{Binding: nativebinding.RunBinding{RunID: "invented-run"}, Hold: model.LiveHold{HeldNotice: model.HeldNotice{Step: "verify"}}}, err)
	var entry map[string]any
	if e := json.Unmarshal(logs.Bytes(), &entry); e != nil || entry["stage"] != stage || !strings.Contains(fmt.Sprint(entry["cause"]), cause) {
		t.Fatal(logs.String(), e)
	}
	problem := publicerr.Classify(result)
	if problem.Reason() != assistpatch.UnavailableReason || problem.Remedy() != commitResumeRemedy || publicerr.CheckMessage(problem.Reason(), 40) != nil || publicerr.CheckMessage(problem.Remedy(), 120) != nil {
		t.Fatal(problem)
	}
	if !errors.Is(result, err) {
		t.Fatal("private cause lost")
	}
}
