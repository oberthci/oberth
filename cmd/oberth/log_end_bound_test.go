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
		for range 1800 {
			page, err := s.page(liveLogContext(t), read, open)
			if err != nil || !page.Meta.Follow || page.Meta.SourceOffset != 0 {
				t.Fatal(page, err)
			}
			read.args.SourceUID, read.args.SourceOffset, read.args.SourceGeneration = page.Meta.SourceUID, new(page.Meta.SourceOffset), new(page.Meta.FollowGeneration)
			<-time.After(time.Second)
		}
		if opens > 16 || time.Since(start) != 30*time.Minute {
			t.Fatal("empty EOF recovery was not paced", opens)
		}
		read.args.SourceStopped = true
		final, err := s.page(liveLogContext(t), read, open)
		if err != nil || final.Meta.Follow {
			t.Fatal("recorded completion waited for reopen pacing", final, err)
		}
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
		for range 1800 {
			page, err := reader.Read(liveLogContext(t), f.run, q)
			if err != nil || page.Content != "" || !page.Meta.Follow {
				t.Fatal("idle recovery lost position", page, err)
			}
			<-time.After(time.Second)
		}
		if transport.opens > 16 || gets-initialGets > 30 || transport.bytes-initialBytes > 15*len(prefix) || len(f.owner.sources.entries) != 1 {
			t.Fatal("idle recovery replayed without a growing pause", transport.opens, gets-initialGets, transport.bytes-initialBytes)
		}
		t.Logf("30-minute idle replay: opens=%d bytes=%d", transport.opens-initialOpens, transport.bytes-initialBytes)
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
