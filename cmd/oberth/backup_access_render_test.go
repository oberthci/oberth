package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/installer"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/secretstore"
	authv1 "k8s.io/api/authentication/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	ktesting "k8s.io/client-go/testing"
)

func TestBackupSnapshotAccessRefusalIsOperatorError(t *testing.T) {
	t.Parallel()
	for _, caller := range []string{"operator", "account"} {
		for _, refusal := range []struct {
			phase  string
			status int
		}{
			{"projection", http.StatusForbidden}, {"projection", http.StatusNotFound},
			{"login", http.StatusBadRequest}, {"login", http.StatusForbidden}, {"login", http.StatusNotFound},
			{"snapshot", http.StatusForbidden}, {"snapshot", http.StatusNotFound},
		} {
			t.Run(fmt.Sprintf("%s/%s/%d", caller, refusal.phase, refusal.status), func(t *testing.T) {
				t.Parallel()
				f := newAccountBackupFixture(t)
				if refusal.phase == "projection" {
					refuseBackupStoreProjection(f.source, refusal.status)
				} else {
					refuseBackupStoreRequest(t, f, refusal.phase, refusal.status)
				}
				var archive installer.Archive
				var err error
				if caller == "account" {
					archive, err = f.engine.BackupAccount(t.Context(), f.job, f.backup)
				} else {
					config := f.backup
					config.Source, config.Options = restoreDatabaseFixture(t)
					config.Recipient = f.profile.BackupRecipient
					archive, err = f.source.engine.BackupInstallation(t.Context(), config)
				}
				assertRenderedSnapshotAccess(t, err)
				if archive.SHA256 != "" {
					t.Fatal("refused backup claimed publication", archive)
				}
				f.unchanged(t)
			})
		}
	}
}

func TestBackupMalformedSnapshotKeepsStoreCause(t *testing.T) {
	t.Parallel()
	for _, caller := range []string{"operator", "account"} {
		t.Run(caller, func(t *testing.T) {
			t.Parallel()
			f := newAccountBackupFixture(t)
			serveMalformedBackupSnapshot(t, f)
			archive, err := runFixtureBackup(t, f, caller)
			if err == nil || archive.SHA256 != "" {
				t.Fatal("malformed snapshot produced a backup", archive, err)
			}
			assertRenderedStoreCause(t, err)
			f.unchanged(t)
		})
	}
}

// serveMalformedBackupSnapshot answers the snapshot with a body larger than
// the inspector's first read, so it rejects the stream before the source ends.
func serveMalformedBackupSnapshot(t *testing.T, f accountBackupFixture) {
	t.Helper()
	backend := configureRestoreSnapshot(t, f.source)
	open := func(context.Context, secretstore.Config) (*secretstore.Client, func(), error) {
		client, err := secretstore.New(secretstore.Connection{URL: "https://store.test", Transport: testTransport(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/v1/sys/storage/raft/snapshot" {
				body := strings.Repeat("private-malformed-snapshot", 4<<10)
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
			}
			return backend.RoundTrip(r)
		})})
		return client, func() {}, err
	}
	f.source.engine.OpenStore, f.engine.OpenStore = open, open
}

func runFixtureBackup(t *testing.T, f accountBackupFixture, caller string) (installer.Archive, error) {
	t.Helper()
	if caller == "account" {
		return f.engine.BackupAccount(t.Context(), f.job, f.backup)
	}
	config := f.backup
	config.Source, config.Options = restoreDatabaseFixture(t)
	config.Recipient = f.profile.BackupRecipient
	return f.source.engine.BackupInstallation(t.Context(), config)
}

func assertRenderedStoreCause(t *testing.T, err error) {
	t.Helper()
	refusal := errorRefusal(installationFailure(err))
	causes := strings.Join(refusal.Context, "\n")
	if refusal.Reason == "Store snapshot access is missing." || !strings.Contains(causes, "Secret store returned an invalid response.") {
		t.Fatalf("malformed snapshot lost its store cause: reason=%q context=%q", refusal.Reason, causes)
	}
	if strings.Contains(err.Error(), "private-malformed") {
		t.Fatal("malformed snapshot leaked store content", err)
	}
}

func refuseBackupStoreProjection(source restoreCluster, status int) {
	source.client.PrependReactor("create", "serviceaccounts", func(action ktesting.Action) (bool, runtime.Object, error) {
		request, ok := action.(ktesting.CreateAction).GetObject().(*authv1.TokenRequest)
		if action.GetSubresource() != "token" || !ok || request.Spec.Audiences[0] == apicontract.BackupSnapshotAudience {
			return false, nil, nil
		}
		resource := schema.GroupResource{Resource: "serviceaccounts"}
		if status == http.StatusNotFound {
			return true, nil, apierrors.NewNotFound(resource, secretstore.BackupRole)
		}
		return true, nil, apierrors.NewForbidden(resource, secretstore.BackupRole, errors.New("store role refused"))
	})
}

func refuseBackupStoreRequest(t *testing.T, f accountBackupFixture, phase string, status int) {
	t.Helper()
	backend := configureRestoreSnapshot(t, f.source)
	open := func(context.Context, secretstore.Config) (*secretstore.Client, func(), error) {
		client, err := secretstore.New(secretstore.Connection{URL: "https://store.test", Transport: testTransport(func(r *http.Request) (*http.Response, error) {
			if phase == "login" && r.URL.Path == "/v1/auth/kubernetes/login" || phase == "snapshot" && r.URL.Path == "/v1/sys/storage/raft/snapshot" {
				return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("private-store-response")), Request: r}, nil
			}
			return backend.RoundTrip(r)
		})})
		return client, func() {}, err
	}
	f.source.engine.OpenStore, f.engine.OpenStore = open, open
}

func assertRenderedSnapshotAccess(t *testing.T, err error) {
	t.Helper()
	const reason = "Store snapshot access is missing."
	const remedy = "Run oberth secretstore setup --backup-only --config FILE --ca-file FILE --token-file FILE; retry."
	if err == nil {
		t.Fatal("backup without snapshot access succeeded")
	}
	refusal := errorRefusal(installationFailure(err))
	if refusal.Reason != reason || refusal.Remedy != remedy {
		t.Fatalf("wrong top-level snapshot access refusal: reason=%q remedy=%q context=%q", refusal.Reason, refusal.Remedy, refusal.Context)
	}
	if len(refusal.Context) != 0 || refusal.Detail != "" || strings.Contains(err.Error(), "invalid response") || strings.Contains(err.Error(), "private-store-response") {
		t.Fatal("access refusal retained a false inspector cause or private response", err, refusal)
	}
	if classified := publicerr.Classify(err); classified.Code() != publicerr.Forbidden {
		t.Fatal("access refusal lost its public classification", classified)
	}
	var diagnostic bytes.Buffer
	if code := (application{diagnostic: &diagnostic}).failed(installationFailure(err)); code != 1 {
		t.Fatal("refused backup did not fail", code)
	}
	if rendered := strings.Join(strings.Fields(diagnostic.String()), " "); rendered != reason+" "+remedy {
		t.Fatal("CLI renderer did not preserve the exact access remedy", diagnostic.String())
	}
}
