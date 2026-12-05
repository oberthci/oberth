package secretstore_test

import (
	"os"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/secretstore"
	"github.com/oberthci/oberth/internal/secretstore/fake"
)

const previousWriterPolicy = `path "oberth/steps/*" { capabilities = ["create", "update", "delete"] }
path "auth/token/revoke-self" { capabilities = ["update"] }`

func TestExternalWriterPolicyReleaseNoteRepairsPresencePolicy(t *testing.T) {
	raw, err := os.ReadFile("../../docs/install.md")
	if err != nil {
		t.Fatal(err)
	}
	_, note, ok := strings.Cut(string(raw), "### v0.30.22 writer policy\n")
	if !ok {
		t.Fatal("external-store release note is missing")
	}
	_, note, ok = strings.Cut(note, "JSON field `policy` set to these two lines\n")
	if !ok {
		t.Fatal("release note omits the JSON policy field")
	}
	_, body, ok := strings.Cut(note, "```hcl\n")
	if !ok {
		t.Fatal("release note omits the exact manual policy update")
	}
	body, _, ok = strings.Cut(body, "\n```")
	if !ok {
		t.Fatal("release note has an unfinished policy block")
	}
	update := map[string]any{"policy": strings.ReplaceAll(body, "<kv_mount>", "oberth")}
	backend := &fake.Store{}
	client, err := secretstore.New(secretstore.Connection{URL: "https://external.oberth.svc", Transport: backend})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err = client.Setup(t.Context(), []byte("operator"), config()); err != nil {
		t.Fatal(err)
	}
	const path = "/sys/policies/acl/oberth-writer"
	backend.Resources[path]["policy"] = previousWriterPolicy
	err = client.Check(t.Context(), []byte("operator"), config())
	if err == nil || !strings.Contains(publicerr.Classify(err).Remedy(), "docs/install.md#v03022-writer-policy") {
		t.Fatal("drift remedy omits the external-store recipe", err)
	}
	if _, err = client.JSON(t.Context(), secretstore.Request{Method: "POST", Path: path, Token: []byte("operator"), Body: update}, nil); err != nil {
		t.Fatal(err)
	}
	if err = client.Check(t.Context(), []byte("operator"), config()); err != nil {
		t.Fatal("documented external-store policy update does not pass check", err)
	}
}
