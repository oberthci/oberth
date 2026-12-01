package secretstore_test

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/secretstore"
	"github.com/oberthci/oberth/internal/secretstore/fake"
)

const previousWriterPolicy = `path "oberth/steps/*" { capabilities = ["create", "update", "delete"] }
path "auth/token/revoke-self" { capabilities = ["update"] }`

func TestUpgradeWriterPolicyAcceptsOnlyExactPreviousPolicy(t *testing.T) {
	for _, mode := range []string{"previous", "custom mount", "current", "whitespace", "extra authority", "older", "missing", "invalid"} {
		t.Run(mode, func(t *testing.T) { upgradeWriterPolicyCase(t, mode) })
	}
}

func upgradeWriterPolicyCase(t *testing.T, mode string) {
	t.Helper()
	backend := &fake.Store{}
	client, err := secretstore.New(secretstore.Connection{URL: "https://store.oberth.svc", Transport: backend})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	cfg := config()
	if mode == "custom mount" {
		cfg.Mount = "installation"
	}
	if err = client.Setup(t.Context(), []byte("operator"), cfg); err != nil {
		t.Fatal(err)
	}
	const path = "/sys/policies/acl/oberth-writer"
	current := backend.Resources[path]["policy"].(string)
	live := writerPolicyFixture(mode, current, cfg)
	if mode == "missing" {
		delete(backend.Resources, path)
	} else {
		backend.Resources[path]["policy"] = live
	}
	checkOrdinaryPolicyDrift(t, client, mode)
	before := len(backend.Calls)
	request := secretstore.BackupAuthorization{Config: cfg, Share: []byte("private-share"), Receipt: filepath.Join(t.TempDir(), "pending.json")}
	err = client.UpgradeWriterPolicy(t.Context(), request)
	updates := mode == "previous" || mode == "custom mount"
	success := updates || mode == "current"
	checkWriterUpgradeOutcome(t, err, success)
	checkWriterUpgradeChanges(t, backend, backend.Calls[before:], updates)
	checkIssuedRootRevoked(t, client, backend.IssuedToken)
	if _, statErr := os.Stat(request.Receipt); !os.IsNotExist(statErr) {
		t.Fatal("confirmed revocation left a blocking receipt", statErr)
	}
	if success {
		if err = client.Check(t.Context(), []byte("operator"), cfg); err != nil {
			t.Fatal("reconciled policy does not pass check", err)
		}
	} else if !reflect.DeepEqual(backend.Resources[path]["policy"], live) {
		t.Fatal("unknown drift was overwritten")
	}
}

func checkIssuedRootRevoked(t *testing.T, client *secretstore.Client, token string) {
	t.Helper()
	code, err := client.JSON(t.Context(), secretstore.Request{Method: "GET", Path: "/auth/token/lookup-self", Token: []byte(token), Accept: 403}, nil)
	if err != nil || code != 403 {
		t.Fatal("issued root token remains usable", err)
	}
}

func writerPolicyFixture(mode, current string, cfg secretstore.Config) any {
	switch mode {
	case "custom mount":
		return strings.ReplaceAll(previousWriterPolicy, "oberth/steps/", cfg.Mount+"/steps/")
	case "current":
		return current
	case "whitespace":
		return previousWriterPolicy + "\n"
	case "extra authority":
		return previousWriterPolicy + `
path "*" { capabilities = ["sudo"] }`
	case "older":
		return strings.ReplaceAll(previousWriterPolicy, `"delete"`, `"delete", "read"`)
	case "missing":
		return nil
	case "invalid":
		return []string{previousWriterPolicy}
	default:
		return previousWriterPolicy
	}
}

func checkOrdinaryPolicyDrift(t *testing.T, client *secretstore.Client, mode string) {
	t.Helper()
	if mode == "previous" && (client.Check(t.Context(), []byte("operator"), config()) == nil || client.Setup(t.Context(), []byte("operator"), config()) == nil) {
		t.Fatal("ordinary check or setup accepted the previous policy")
	}
}

func checkWriterUpgradeOutcome(t *testing.T, err error, success bool) {
	t.Helper()
	if (err == nil) != success {
		t.Fatal("upgrade did not enforce the exact previous policy", err)
	}
	if !success {
		refusal := publicerr.Classify(err)
		if refusal.Reason() != "Secret store configuration differs from the reviewed policy." || len(refusal.Reason()) > 80 || len(refusal.Remedy()) > 120 {
			t.Fatal("drift lost its existing bounded refusal", err)
		}
	}
}

func checkWriterUpgradeChanges(t *testing.T, backend *fake.Store, calls []fake.Call, updates bool) {
	t.Helper()
	writes := 0
	for _, call := range calls {
		if call.Method == "POST" && call.Path == "/sys/policies/acl/oberth-writer" {
			writes++
		} else if call.Method != "GET" && call.Method != "PUT" && call.Path != "/auth/token/revoke-self" {
			t.Fatal("upgrade changed an unrelated resource", call)
		}
	}
	wantWrites := 0
	if updates {
		wantWrites = 1
	}
	if writes != wantWrites || !backend.Revoked || !slices.Contains(backend.RevokedTokens, backend.IssuedToken) {
		t.Fatal("upgrade wrote unexpectedly or retained root authority", writes, backend.Revoked)
	}
}
