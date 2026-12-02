package api_test

import (
	"context"
	"io"
	"strings"
	"testing"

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
