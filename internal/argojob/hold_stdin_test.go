package argojob

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/oberthci/oberth/internal/model"
	"strings"
	"testing"
)

func TestHoldExecStdinReachesCommand(t *testing.T) {
	o, path, _ := testHoldOwner(t)
	o.runtime.socket = path
	var out, detail bytes.Buffer
	payload := "diff --git a/example b/example\n+hello\n"
	code := o.runtime.client(context.Background(), []string{"exec", "--pod-uid", "uid", "--generation", "1", "--operation-id", "input", "--stdin", "true", "--", "cat"}, HoldIO{In: strings.NewReader(payload), Out: &out, Err: &detail})
	if code != 0 || out.String() != payload {
		t.Fatal("stdin did not reach command", code, out.String(), detail.String())
	}
}

func TestHoldStatusAdvertisesInputBound(t *testing.T) {
	o, path, _ := testHoldOwner(t)
	o.runtime.socket = path
	var out, detail bytes.Buffer
	code := o.runtime.client(t.Context(), []string{"status", "--pod-uid", "uid", "--generation", "1", "--operation-id", "input-support"}, HoldIO{Out: &out, Err: &detail})
	frame, _, ok := holdReply(detail.Bytes())
	if code != 0 || !ok || frame.StdinLimit != model.MaxHoldStdin || frame.OperationID != "input-support" || frame.Generation != 1 {
		t.Fatal("status lost authenticated stdin bound", code, frame)
	}
}

func TestHoldExecStdinBoundAndPatchOnly(t *testing.T) {
	o, _, _ := testHoldOwner(t)
	var request holdRequest
	if err := json.Unmarshal([]byte(`{"v":3,"op":"exec","uid":"uid","generation":1,"operation_id":"bounded","argv":["cat"]}`), &request); err != nil {
		t.Fatal(err)
	}
	request.Stdin = strings.Repeat("x", model.MaxHoldStdin+1)
	if validHoldRequest(request) {
		t.Fatal("oversized stdin accepted")
	}
	request.Stdin = "patch"
	o.config.patchOnly = true
	child, frame, _, _ := o.admit(t.Context(), request)
	if child != nil || frame.Reason != "patch-only hold: exec disabled" {
		t.Fatal("stdin bypassed patch-only", frame)
	}
}
