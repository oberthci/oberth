package main

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"syscall"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestUpgradeCountsLiveHoldsAcrossRunPages(t *testing.T) {
	bindings := fake.Bindings()
	pages, lists := 0, 0
	bindings.RunList.Handler = &fake.Handler[apicontract.RunListArgs, apicontract.RunPage]{Run: func(_ context.Context) (apicontract.RunPage, error) {
		pages++
		page := apicontract.RunPage{Runs: []apicontract.RunRecord{{RunSummary: stepmodel.RunSummary{ID: "held"}}}}
		if pages == 1 {
			page.NextCursor = "next"
		}
		return page, nil
	}}
	bindings.RunHoldList.Handler = &fake.Handler[apicontract.RunHoldListArgs, apicontract.HoldPage]{Run: func(_ context.Context) (apicontract.HoldPage, error) {
		lists++
		return apicontract.HoldPage{Holds: []model.LiveHold{
			{HeldNotice: model.HeldNotice{PodUID: "held", Generation: 1}},
			{HeldNotice: model.HeldNotice{PodUID: "unknown"}, AvailabilityUnknown: true},
			{HeldNotice: model.HeldNotice{Reason: "unarmed step"}},
		}}, nil
	}}
	_, remote, _ := installationTestRemote(t, bindings)
	count, err := (&installationSnapshot{remote: remote}).liveHolds(t.Context())
	if err != nil || count.Count != 4 || pages != 2 || lists != 2 {
		t.Fatal("upgrade did not count every hold", count, pages, lists, err)
	}
}

func TestUpgradeLiveHoldsPreviousAdministrator(t *testing.T) {
	for _, stage := range []string{"run_list", "run_hold_list"} {
		t.Run(stage, func(t *testing.T) {
			bindings := upgradeHoldBindings()
			refused := publicerr.New(publicerr.Forbidden, "Administrator changed.", "Use the previous administrator.", nil)
			if stage == "run_list" {
				bindings.RunList.Handler = &fake.Handler[apicontract.RunListArgs, apicontract.RunPage]{Error: refused}
			} else {
				bindings.RunHoldList.Handler = &fake.Handler[apicontract.RunHoldListArgs, apicontract.HoldPage]{Error: refused}
			}
			_, remote, _ := installationTestRemote(t, bindings)
			_, previous, _ := installationTestRemote(t, upgradeHoldBindings())
			connections := 0
			s := &installationSnapshot{remote: remote, connectPrevious: func() (*client.Client, error) { connections++; return previous, nil }}
			for range 2 {
				count, err := s.liveHolds(t.Context())
				if err != nil || count.Count != 1 || connections != 1 {
					t.Fatal("previous administrator did not preserve the hold check", count, connections, err)
				}
			}
		})
	}
}

func upgradeHoldBindings() apicontract.Bindings {
	bindings := fake.Bindings()
	bindings.RunList.Handler = &fake.Handler[apicontract.RunListArgs, apicontract.RunPage]{Value: apicontract.RunPage{
		Runs: []apicontract.RunRecord{{RunSummary: stepmodel.RunSummary{ID: "held"}}},
	}}
	bindings.RunHoldList.Handler = &fake.Handler[apicontract.RunHoldListArgs, apicontract.HoldPage]{Value: apicontract.HoldPage{
		Holds: []model.LiveHold{{HeldNotice: model.HeldNotice{PodUID: "held", Generation: 1}}, {HeldNotice: model.HeldNotice{Reason: "unarmed"}}},
	}}
	return bindings
}

func unreachableHoldClient(t *testing.T, cause error) *client.Client {
	t.Helper()
	remote, err := client.New(client.Config{Options: client.Options{URL: "https://unreachable.example/mcp"}, Transport: testTransport(func(*http.Request) (*http.Response, error) {
		return nil, cause
	})})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(remote.Close)
	return remote
}

func TestUpgradeLiveHoldsUnreachableServer(t *testing.T) {
	for _, fallback := range []string{"none", "unreachable", "held"} {
		t.Run(fallback, func(t *testing.T) {
			cause := &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
			remote := unreachableHoldClient(t, cause)
			var notes bytes.Buffer
			s := &installationSnapshot{remote: remote, holdNotes: &notes}
			var previous *client.Client
			switch fallback {
			case "unreachable":
				previous = unreachableHoldClient(t, cause)
			case "held":
				_, previous, _ = installationTestRemote(t, upgradeHoldBindings())
			}
			if previous != nil {
				s.connectPrevious = func() (*client.Client, error) { return previous, nil }
			}
			count, err := s.liveHolds(t.Context())
			if err != nil {
				t.Fatal("unreachable server blocked recovery", err)
			}
			if fallback == "held" {
				if count.Count != 1 || notes.Len() != 0 {
					t.Fatal("fallback hold was skipped", count, notes.String())
				}
			} else if count.Count != 0 || !strings.Contains(notes.String(), "Live hold check skipped: server unreachable") || strings.Count(notes.String(), "\n") != 1 {
				t.Fatal("offline skip lost its one-line note", count, notes.String())
			}
		})
	}
}

func TestUpgradeLiveHoldsKeepsRespondingServerErrors(t *testing.T) {
	for _, code := range []publicerr.Code{publicerr.Forbidden, publicerr.Unavailable, publicerr.Invariant} {
		t.Run(string(code), func(t *testing.T) {
			bindings := upgradeHoldBindings()
			bindings.RunList.Handler = &fake.Handler[apicontract.RunListArgs, apicontract.RunPage]{Error: publicerr.New(code, "Hold check refused.", "Retry later.", nil)}
			_, remote, _ := installationTestRemote(t, bindings)
			var notes bytes.Buffer
			_, err := (&installationSnapshot{remote: remote, holdNotes: &notes}).liveHolds(t.Context())
			if err == nil || publicerr.Classify(err).Code() != code || notes.Len() != 0 {
				t.Fatal("responding server error was skipped", err, notes.String())
			}
		})
	}
	for _, cause := range []error{context.Canceled, context.DeadlineExceeded, errors.New("malformed reply")} {
		var notes bytes.Buffer
		_, err := (&installationSnapshot{remote: unreachableHoldClient(t, cause), holdNotes: &notes}).liveHolds(t.Context())
		if err == nil || notes.Len() != 0 {
			t.Fatal("non-dial error was skipped", cause, err, notes.String())
		}
	}
}
