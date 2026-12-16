package argojob

import (
	"context"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"sigs.k8s.io/yaml"

	argosync "github.com/argoproj/argo-workflows/v4/workflow/sync"
)

func TestDefaultAssistHoldExpiresAndFreesRunSlot(t *testing.T) {
	ttl := shippedDefaultHoldTTL(t)
	notice := int64(admissioncontract.DefaultHoldNoticeTTL / time.Second)
	r, clock := testHoldRuntime(t)
	originalEnv := r.env
	r.env = func(key string) string {
		if key == "OBERTH_HOLD_NOTICE_TTL" {
			return strconv.FormatInt(notice, 10)
		}
		if key == "OBERTH_HOLD_TTL" {
			return strconv.FormatInt(ttl, 10)
		}
		return originalEnv(key)
	}
	slots := argosync.NewMultiThrottler(1, 0, func(string) {})
	slots.Add("runs/held", 0, clock.Now())
	slots.Add("runs/next", 0, clock.Now())
	if !slots.Admit("runs/held") || slots.Admit("runs/next") {
		t.Fatal("held workflow did not occupy the only run slot")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	diagnostic := &holdReadyWriter{ready: make(chan struct{})}
	ended := make(chan int, 1)
	go func() {
		ended <- r.dispatch(ctx, []string{"run", "--", "sh", "-c", "exit 7"}, HoldIO{In: strings.NewReader(""), Out: io.Discard, Err: diagnostic})
	}()
	timer := <-clock.timers
	<-diagnostic.ready
	_, next := sendHold(t, filepath.Join(r.root, "hold.sock"), holdRequest{Version: holdProtocol, UID: "uid", Op: "status"})
	if frame := finalHold(t, next); frame.Type != "held" || frame.TTL != ttl || clock.duration(timer) != time.Duration(notice)*time.Second {
		t.Fatal("default hold lost its bounded lifetime", frame, clock.duration(timer))
	}
	clock.advance(time.Duration(notice-1) * time.Second)
	select {
	case code := <-ended:
		t.Fatal("default hold expired early", code)
	default:
	}
	if slots.Admit("runs/next") {
		t.Fatal("live hold released the run slot")
	}
	clock.advance(time.Second)
	timer <- clock.Now()
	assertExpiredHold(t, r, ended)
	// The native controller removes a completed Workflow from its run throttle.
	slots.Remove("runs/held")
	if !slots.Admit("runs/next") {
		t.Fatal("expired default hold kept the next workflow from its slot")
	}
}

func shippedDefaultHoldTTL(t *testing.T) int64 {
	t.Helper()
	raw, err := os.ReadFile("../../charts/oberth/values.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var values struct {
		Assist struct {
			DefaultTTL int64 `json:"default_ttl_seconds"`
		} `json:"assist"`
	}
	if err := yaml.Unmarshal(raw, &values); err != nil {
		t.Fatal(err)
	}
	return values.Assist.DefaultTTL
}
