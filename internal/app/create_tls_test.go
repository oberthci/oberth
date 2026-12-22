package app_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	wfclient "github.com/argoproj/argo-workflows/v4/pkg/client/clientset/versioned"
	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/argojob"
	nativefake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/identityname"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"k8s.io/client-go/rest"
	"net"
	"net/http"
	"strings"
	"testing"
)

type rvTLS struct{ attempts, gets, dials int }

func (r *rvTLS) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method == "GET" {
		r.gets++
		return rvStatus(req, 404, "NotFound", "workflows.argoproj.io not found")
	}
	r.attempts++
	tr := &http.Transport{DialTLSContext: func(context.Context, string, string) (net.Conn, error) {
		r.dials++
		// No connection exists. The HTTP transport cannot write a request.
		return nil, &tls.CertificateVerificationError{Err: x509.UnknownAuthorityError{Cert: &x509.Certificate{}}}
	}}
	return tr.RoundTrip(req)
}

func TestTLSVerificationFailureNeverDispatchesOrRecovers(t *testing.T) {
	f, _, _ := failedCreateFixture(t)
	rt := new(rvTLS)
	client, err := wfclient.NewForConfig(&rest.Config{Host: "https://fixture.invalid", Transport: rt})
	landedOK(t, err)
	pipeline, err := identityname.Name(identityname.Key{Repository: request().Repository}, identityname.PipelineCI)
	landedOK(t, err)
	workflows := argojob.WorkflowClient{Client: client.ArgoprojV1alpha1(), Namespace: "runs"}
	f.d.Native = newTestExecutor(t, argojob.Config{Workflows: workflows, Runs: f.runs.Store, Progress: f.runs.Store, Accounts: nativefake.Accounts{Names: map[string]string{pipeline: "pipeline-uid"}}, Now: landedClock})
	s, err := app.New(f.d)
	landedOK(t, err)
	defer s.Close(context.Background())
	out, err := s.Deliver(t.Context(), f.gate(t, s))
	landedOK(t, err)
	row, err := f.runs.Run(t.Context(), "r1")
	landedOK(t, err)
	t.Logf("attempts=%d TLS failures=%d connections=0 GET=%d result=%s stored=%s finished=%t answer=%q", rt.attempts, rt.dials, rt.gets, out.Outcomes[0].State, row.Status, row.FinishedAt != nil, out.Lines())
	checkTLSFailedCreate(t, rt, out, row)
	landedOK(t, s.Close(t.Context()))
	for i := 1; i <= 2; i++ {
		srv, err := app.New(f.d)
		landedOK(t, err)
		landedOK(t, srv.Recover(t.Context()))
		after, err := f.runs.Run(t.Context(), "r1")
		landedOK(t, err)
		t.Logf("restart=%d attempts=%d GET=%d status=%s uid=%q", i, rt.attempts, rt.gets, after.Status, after.Origin.WorkflowUID)
		if rt.attempts != 1 || rt.gets != 0 || after.Status != stepmodel.RunFailed {
			t.Fatal("restart retried a TLS refusal", after, rt.attempts, rt.gets)
		}
		landedOK(t, srv.Close(t.Context()))
	}
}

func checkTLSFailedCreate(t *testing.T, rt *rvTLS, out app.PushResult, row stateport.Run) {
	t.Helper()
	if rt.attempts != 1 || rt.dials != 1 || rt.gets != 0 || !strings.Contains(out.Lines()[0], "Workflow API TLS verification failed. Push a new commit") || row.Status != stepmodel.RunFailed || row.DisplayReason != stateport.ReasonCreateRefused || row.FinishedAt == nil || out.Outcomes[0].State != "failed" {
		t.Error("TLS verification prevented dispatch but the run was left pending")
	}
}
