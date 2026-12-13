package main

import (
	"bytes"
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stepmodel"
)

const rollbackHoldNote = "Live holds could not be checked; continuing rollback."

func rollbackHoldAnswerWith(status int, body string) testTransport {
	return func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"text/html"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
	}
}

func rollbackHoldFailure(cause error) testTransport {
	return func(*http.Request) (*http.Response, error) { return nil, cause }
}

// Every way a broken server can fail to name live holds, as the client sees it.
func unreadableHoldTransports() map[string]testTransport {
	return map[string]testTransport{
		"refused dial":      rollbackHoldFailure(&net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}),
		"reset":             rollbackHoldFailure(&net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET}),
		"closed":            rollbackHoldFailure(io.EOF),
		"certificate":       rollbackHoldFailure(x509.UnknownAuthorityError{}),
		"bad gateway":       rollbackHoldAnswerWith(http.StatusBadGateway, "bad gateway"),
		"unavailable":       rollbackHoldAnswerWith(http.StatusServiceUnavailable, ""),
		"unexpected answer": rollbackHoldAnswerWith(http.StatusOK, "<html>sign in</html>"),
		"unauthorized":      rollbackHoldAnswerWith(http.StatusUnauthorized, ""),
		"forbidden":         rollbackHoldAnswerWith(http.StatusForbidden, ""),
		"hanging": func(r *http.Request) (*http.Response, error) {
			<-r.Context().Done()
			return nil, r.Context().Err()
		},
	}
}

func rollbackHoldSource(t *testing.T, transport http.RoundTripper) (*installationSnapshot, *bytes.Buffer) {
	t.Helper()
	remote, err := client.New(client.Config{Options: client.Options{URL: "https://server.example/mcp"}, Transport: transport})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(remote.Close)
	notes := &bytes.Buffer{}
	return &installationSnapshot{remote: remote, holdNotes: notes}, notes
}

func TestRollbackHoldsUnreadableServerIsBoundedAndSaidOnce(t *testing.T) {
	for name, transport := range unreadableHoldTransports() {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				source, notes := rollbackHoldSource(t, transport)
				// Rollback asks again before its first write.
				for range 2 {
					// A check that outlives its answer limit ends as a cancelled rollback.
					ctx, cancel := context.WithTimeout(t.Context(), rollbackHoldAnswer+time.Second)
					holds, err := source.rollbackHolds(ctx)
					cancel()
					if err != nil || holds.Count != 0 {
						t.Fatal("unreadable holds stopped rollback or outlived the limit", holds, err)
					}
				}
				if notes.String() != rollbackHoldNote+"\n" {
					t.Fatal("skip is not said in one line", notes)
				}
			})
		})
	}
}

// The same answers still refuse an upgrade; only a failed dial is skipped there.
func TestUpgradeHoldsKeepRefusingAnUnreadableServer(t *testing.T) {
	for name, transport := range unreadableHoldTransports() {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				source, notes := rollbackHoldSource(t, transport)
				_, err := source.liveHolds(t.Context())
				if skipped := name == "refused dial"; skipped != (err == nil) || skipped != (notes.Len() != 0) {
					t.Fatal("upgrade hold refusal changed", err, notes)
				}
			})
		})
	}
}

func TestRollbackHoldsToolRefusalContinues(t *testing.T) {
	for _, stage := range []string{"run_list", "run_hold_list"} {
		for _, code := range []publicerr.Code{publicerr.Forbidden, publicerr.Unavailable, publicerr.Invariant} {
			t.Run(stage+"/"+string(code), func(t *testing.T) {
				bindings := upgradeHoldBindings()
				refused := publicerr.New(code, "Hold check refused.", "Retry later.", nil)
				if stage == "run_list" {
					bindings.RunList.Handler = &fake.Handler[apicontract.RunListArgs, apicontract.RunPage]{Error: refused}
				} else {
					bindings.RunHoldList.Handler = &fake.Handler[apicontract.RunHoldListArgs, apicontract.HoldPage]{Error: refused}
				}
				_, remote, _ := installationTestRemote(t, bindings)
				var notes bytes.Buffer
				holds, err := (&installationSnapshot{remote: remote, holdNotes: &notes}).rollbackHolds(t.Context())
				if err != nil || holds.Count != 0 || notes.String() != rollbackHoldNote+"\n" {
					t.Fatal("refused hold check stopped rollback", holds, err, notes.String())
				}
			})
		}
	}
}

// A hold that the server named refuses, even when a later answer fails.
func TestRollbackHoldsNamedHoldRefusesDespiteLaterFailure(t *testing.T) {
	bindings := upgradeHoldBindings()
	bindings.RunList.Handler = &fake.Handler[apicontract.RunListArgs, apicontract.RunPage]{Value: apicontract.RunPage{
		Runs: []apicontract.RunRecord{{RunSummary: stepmodel.RunSummary{ID: "first"}}, {RunSummary: stepmodel.RunSummary{ID: "second"}}},
	}}
	lists := 0
	bindings.RunHoldList.Handler = &fake.Handler[apicontract.RunHoldListArgs, apicontract.HoldPage]{Run: func(context.Context) (apicontract.HoldPage, error) {
		if lists++; lists > 1 {
			return apicontract.HoldPage{}, publicerr.New(publicerr.Unavailable, "Holds unreadable.", "Retry later.", nil)
		}
		return apicontract.HoldPage{Holds: []model.LiveHold{{HeldNotice: model.HeldNotice{PodUID: "held", Generation: 1}}}}, nil
	}}
	_, remote, _ := installationTestRemote(t, bindings)
	var notes bytes.Buffer
	holds, err := (&installationSnapshot{remote: remote, holdNotes: &notes, holdProfile: "installed"}).rollbackHolds(t.Context())
	if err != nil || holds.Count != 1 || holds.Profile != "installed" || notes.Len() != 0 {
		t.Fatal("named hold was skipped", holds, err, notes.String())
	}
}

func TestRollbackHoldsUnreadablePreviousAdministratorContinues(t *testing.T) {
	source, notes := rollbackHoldSource(t, rollbackHoldFailure(&net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}))
	source.connectPrevious = func() (*client.Client, error) { return nil, errors.New("previous administrator key is missing") }
	if holds, err := source.rollbackHolds(t.Context()); err != nil || holds.Count != 0 || notes.String() != rollbackHoldNote+"\n" {
		t.Fatal("missing previous administrator stopped rollback", holds, err, notes)
	}
}

func TestRollbackHoldsCancellationNeverContinues(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	source, notes := rollbackHoldSource(t, testTransport(func(r *http.Request) (*http.Response, error) {
		cancel()
		<-r.Context().Done()
		return nil, r.Context().Err()
	}))
	if _, err := source.rollbackHolds(ctx); !errors.Is(err, context.Canceled) || notes.Len() != 0 {
		t.Fatal("cancelled rollback continued", err, notes)
	}
}

// The whole command: a proxy that answers for a dead server cannot stop it.
func TestRollbackCommandContinuesBehindDeadServerProxy(t *testing.T) {
	f := signedMaintenanceFixture(t)
	upgradeSignedFixture(t, &f)
	f.session.app.config = client.Config{Now: f.session.engine.Now, Transport: rollbackHoldAnswerWith(http.StatusBadGateway, "bad gateway")}
	f.session.engine.Cluster.Config.WrapTransport = func(http.RoundTripper) http.RoundTripper { return activeWorkflowTransport() }
	app, out, diagnostic := f.rollbackApplication(t)
	code := app.run(t.Context(), []string{"rollback", "--release-dir", f.previous, "--yes"})
	if code != 0 || f.charts.History.Latest.Version != "v0.30.24" {
		t.Fatal("proxy error stopped rollback", code, out, diagnostic)
	}
	if strings.Count(out.String(), rollbackHoldNote) != 1 || !strings.Contains(out.String(), "Rolled back to v0.30.24") {
		t.Fatal("rollback hid the skipped check", out)
	}
}

func activeWorkflowTransport() testTransport {
	return func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"apiVersion":"argoproj.io/v1alpha1","kind":"WorkflowList","items":[{"metadata":{"name":"active"},"status":{"phase":"Running"}}]}`))}, nil
	}
}

// A single-container run holds a node without a step name. The refusal names
// the node; the printed command must leave the step out to select that hold.
func TestMaintenanceReleaseCommandSelectsUnnamedStep(t *testing.T) {
	id := fmt.Sprintf("%08x%024x", 1, 0)
	for _, command := range []string{"upgrade", "rollback"} {
		t.Run(command, func(t *testing.T) {
			bindings := maintenanceTextBindings(1)
			bindings.RunHoldList.Handler = &fake.Handler[apicontract.RunHoldListArgs, apicontract.HoldPage]{Value: apicontract.HoldPage{
				Holds: []model.LiveHold{{HeldNotice: model.HeldNotice{NodeID: "single-node", PodUID: "held", Generation: 1}}},
			}}
			code, text := runHeldMaintenance(t, command, bindings)
			if code != 1 || !strings.Contains(text, "step single-node;") {
				t.Fatal("unnamed hold lost its node", code, text)
			}
			assertMaintenanceReleaseCommand(t, text, id, "")
		})
	}
}
