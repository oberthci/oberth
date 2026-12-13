package main

import (
	"context"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/publicerr"
	core "k8s.io/api/core/v1"
)

//nolint:forbidigo // Measures virtual time inside synctest.
func TestReviewLogendEmptyEOFMustHaveBound(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sessions sourceSessions
		defer sessions.closeRun("")
		read := testSourceRead()
		opens := 0
		open := func(context.Context, bool) (io.ReadCloser, error) {
			opens++
			return io.NopCloser(strings.NewReader("")), nil
		}
		s, err := sessions.session(liveLogContext(t), read, open)
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		for i := 0; i <= 1800; i++ {
			p, err := s.page(liveLogContext(t), read, open)
			if err != nil {
				t.Logf("bounded after %s, opens=%d: %v", time.Since(start), opens, err)
				if publicerr.Classify(err).Reason() != "Live log is unavailable." || opens > 11 || time.Since(start) > 11*time.Second {
					t.Fatal("wrong empty-EOF bound", opens, err)
				}
				return
			}
			if !p.Meta.Follow {
				t.Fatal("empty EOF falsely reported completion")
			}
			read.args.SourceUID, read.args.SourceOffset, read.args.SourceGeneration = p.Meta.SourceUID, new(p.Meta.SourceOffset), new(p.Meta.FollowGeneration)
			if i < 1800 {
				<-time.After(time.Second)
			}
		}
		t.Fatalf("still following after %s: opens=%d, active_sessions=%d; no progress, no terminal state", time.Since(start), opens, len(sessions.entries))
	})
}
func TestReviewLogendIdlePrefixCost(t *testing.T) {
	f, pods, _ := heldLogReader(t)
	prefix := strings.Repeat("old\n", 20000)
	pods.text = prefix
	transport := &eofLogPods{heldReadPods: pods}
	f.config.Pods = transport
	f.owner.native = argojob.New(f.config)
	gets := 0
	pods.GetFunc = func() (*core.Pod, error) { gets++; return pods.Object.DeepCopy(), nil }
	synctest.Test(t, func(t *testing.T) {
		defer f.owner.sources.closeRun("")
		reader := serverLogs{f.owner}
		q := apicontract.RunLogsArgs{ID: f.run.ID, NodeID: "node", Container: "main", SourceOffset: new(int64(0))}
		first, err := reader.Read(liveLogContext(t), f.run, q)
		if err != nil || first.Content != prefix {
			t.Fatal("setup", err)
		}
		q.SourceUID, q.SourceOffset, q.SourceGeneration = first.Meta.SourceUID, new(first.Meta.SourceOffset), new(first.Meta.FollowGeneration)
		initialGets, initialOpens, initialBytes := gets, transport.opens, transport.bytes
		polls := 0
		for ; polls < 1800; polls++ {
			p, err := reader.Read(liveLogContext(t), f.run, q)
			if err != nil {
				t.Logf("EOF stopped on poll %d; extra Pod GET=%d log opens=%d prefix bytes=%d error=%v", polls+1, gets-initialGets, transport.opens-initialOpens, transport.bytes-initialBytes, err)
				if publicerr.Classify(err).Reason() != "Live log is unavailable." || transport.opens > 11 || gets-initialGets > 20 || transport.bytes-initialBytes > 10*len(prefix) || len(f.owner.sources.entries) != 0 {
					t.Fatal("unbounded EOF recovery", transport.opens, err)
				}
				return
			}
			if p.Content != "" {
				t.Fatalf("repeated historical output: %q", p.Content)
			}
			<-time.After(time.Second)
		}
		t.Logf("idle polls=%d extra Pod GET=%d log opens=%d bytes=%d prefix_bytes=%d", polls, gets-initialGets, transport.opens-initialOpens, transport.bytes-initialBytes, len(prefix))
		if transport.opens > 11 {
			t.Fatal("idle following repeatedly reopens and replays whole prefix")
		}
		t.Fatal("EOF recovery never ended")
	})
}

//nolint:forbidigo // Measures virtual time inside synctest.
func TestReviewLogendHealthyThirtyMinuteIdle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sessions sourceSessions
		defer sessions.closeRun("")
		prefix := strings.Repeat("old\n", 20000)
		source := &sequentialSource{body: strings.NewReader(prefix)}
		opens := 0
		open := func(context.Context, bool) (io.ReadCloser, error) { opens++; return source, nil }
		read := testSourceRead()
		session, err := sessions.session(liveLogContext(t), read, open)
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		for i := 0; i <= 1800; i++ {
			page, err := session.page(liveLogContext(t), read, open)
			if err != nil {
				t.Fatal(err)
			}
			if i > 0 && page.Content != "" {
				t.Fatal("repeated output")
			}
			read.args.SourceOffset = new(page.Meta.SourceOffset)
			if i < 1800 {
				<-time.After(time.Second)
			}
		}
		t.Logf("healthy idle %s: total opens=%d total bytes=%d", time.Since(start), opens, source.bytes)
		if opens != 1 || source.bytes != int64(len(prefix)) {
			t.Fatal("healthy stream repeated native I/O")
		}
	})
}
