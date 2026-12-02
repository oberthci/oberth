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

func TestLivePreviewSharesNativeStreamIdentityLimit(t *testing.T) {
	var releases []func()
	defer func() {
		for _, release := range releases {
			release()
		}
	}()
	opened := make(chan struct{}, 1)
	f := setup(t, func(c *api.Config, b *apicontract.Bindings) {
		c.Streams = fakePreviewStreams(opened)
		// The handler models a bounded preview and holds slots only for this test.
		b.RunLogs.Handler = apicontract.HandlerFunc[apicontract.RunLogsArgs, apicontract.LogResult](func(_ context.Context, _ apicontract.Caller, _ apicontract.RunLogsArgs) (apicontract.Call[apicontract.LogResult], error) {
			return func(ctx context.Context) (apicontract.LogResult, error) {
				release, err := apicontract.ReserveNativeLog(ctx)
				if err != nil {
					return apicontract.LogResult{}, err
				}
				releases = append(releases, release)
				return apicontract.LogResult{Content: "preview"}, nil
			}, nil
		})
	})
	for range 63 {
		assertSuccess(t, request(f, "GET", "/api/runs/12345678/logs", nil))
	}
	holdCapacityConnection(t, f, "native", opened)
	for _, wire := range []string{request(f, "GET", "/api/runs/12345678/logs", nil).Body.String(), rpc(f, "run_logs", map[string]string{"id": "12345678"}).Body.String()} {
		if !strings.Contains(wire, "Identity log stream limit reached.") {
			t.Fatal("preview bypassed native identity cap", wire)
		}
	}
	rotated := admin()
	rotated.CredentialID = "another-key"
	f.auth.Set(rotated, nil)
	if w := request(f, "GET", "/api/runs/12345678/logs", nil); w.Code != 503 {
		t.Fatal("credential rotation bypassed cap", w.Code, w.Body.String())
	}
	other := admin()
	other.Actor.Identity = "other"
	f.auth.Set(other, nil)
	assertSuccess(t, request(f, "GET", "/api/runs/12345678/logs", nil))
	f.auth.Set(admin(), nil)
	releases[0]()
	assertSuccess(t, request(f, "GET", "/api/runs/12345678/logs", nil))
}

func fakePreviewStreams(opened chan struct{}) *fake.Streams {
	return &fake.Streams{Open: func(context.Context, apicontract.Caller, apicontract.ContainerArgs) (io.ReadCloser, error) {
		reader, writer := io.Pipe()
		opened <- struct{}{}
		return &closeReader{ReadCloser: reader, writer: writer, closed: make(chan struct{}, 1)}, nil
	}}
}
