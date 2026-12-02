package api_test

import (
	"context"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

func TestNativeStreamFollowsHeldSource(t *testing.T) {
	f := setup(t, func(c *api.Config, _ *apicontract.Bindings) {
		c.Streams = &fake.Streams{Open: func(_ context.Context, _ apicontract.Caller, q apicontract.ContainerArgs) (io.ReadCloser, error) {
			if !q.Follow {
				t.Error("stream route opened a snapshot; a held source would end immediately")
			}
			return io.NopCloser(strings.NewReader("stats.go\noberth-hold: command exited 1\n")), nil
		}}
	})
	pending := startSSE(f, "/api/runs/12345678/containerlog/stream?node_id=held&container=main", "GET", "")
	defer pending.cancel()
	<-pending.joined
	w := pending.writer
	if w.Code != 200 || !strings.Contains(w.Body.String(), "oberth-hold") {
		t.Fatal("held output lost", w.Code, w.Body.String())
	}
}

func TestNativeStreamRejectsFollowArgument(t *testing.T) {
	for _, query := range []string{"&follow=false", "&follow=true", "&follow="} {
		t.Run(query, func(t *testing.T) {
			f := setup(t, func(c *api.Config, _ *apicontract.Bindings) {
				c.Streams = &fake.Streams{Open: func(context.Context, apicontract.Caller, apicontract.ContainerArgs) (io.ReadCloser, error) {
					t.Error("stream route accepted an unsupported follow argument")
					return io.NopCloser(strings.NewReader("")), nil
				}}
			})
			pending := startSSE(f, "/api/runs/12345678/containerlog/stream?node_id=held&container=main"+query, "GET", "")
			defer pending.cancel()
			<-pending.joined
			w := pending.writer
			if w.Code != 400 || !strings.Contains(w.Body.String(), "follow") {
				t.Fatal("unsupported follow argument was not rejected", w.Code, w.Body.String())
			}
		})
	}
}

func TestNativeStreamEndsOnAssistCheckpoint(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		opened := make(chan struct{})
		closed := make(chan struct{}, 1)
		sequence := int64(7)
		f := setup(t, func(c *api.Config, _ *apicontract.Bindings) {
			c.Streams = &fake.Streams{Open: func(context.Context, apicontract.Caller, apicontract.ContainerArgs) (io.ReadCloser, error) {
				reader, writer := io.Pipe()
				close(opened)
				return &closeReader{ReadCloser: reader, writer: writer, closed: closed}, nil
			}, Check: func(_ context.Context, _ apicontract.Caller, q apicontract.ContainerArgs) (int64, error) {
				if q.ID != "12345678" || q.NodeID != "held" || q.Container != "main" {
					t.Error("checkpoint used another container", q)
				}
				return sequence, nil
			}}
		})
		p := startSSE(f, "/api/runs/12345678/containerlog/stream?node_id=held&container=main", "GET", "")
		defer p.cancel()
		<-opened
		<-f.clock.Started
		f.clock.Advance(time.Second)
		synctest.Wait()
		select {
		case <-p.joined:
			t.Fatal("unchanged checkpoint ended live stream")
		default:
		}
		sequence++
		f.clock.Advance(time.Second)
		synctest.Wait()
		select {
		case <-p.joined:
		default:
			p.cancel()
			<-p.joined
			t.Fatal("assist checkpoint left native stream open")
		}
		select {
		case <-closed:
		default:
			t.Fatal("checkpoint did not close source")
		}
		if f.clock.ActiveTickers() != 0 {
			t.Fatal("checkpoint leaked stream ticker")
		}
	})
}
