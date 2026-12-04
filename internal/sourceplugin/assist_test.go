package sourceplugin

import (
	"encoding/base64"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/sourcedelivery"
)

func TestAssistUnavailableRemedyNamesServerWarning(t *testing.T) {
	response := &http.Response{StatusCode: 410, Body: io.NopCloser(strings.NewReader(`{"version":1,"code":"gone","message":"assist source unavailable"}`))}
	err := responseFailure(response)
	if err == nil || err.Error() != assistpatch.UnavailableReason+". "+assistpatch.UnavailableRemedy || strings.Contains(err.Error(), "Push") {
		t.Fatal("fresh run received a misleading patch remedy", err)
	}
}

func TestAssistManifestReceiptAndPrivateState(t *testing.T) {
	m := assistpatch.Empty().Manifest("run", strings.Repeat("a", 40), "native", "pod")
	b, err := m.Encode()
	if err != nil {
		t.Fatal(err)
	}
	value := base64.RawStdEncoding.EncodeToString(b)
	receipt, err := sourcedelivery.EncodeReceipt(sourcedelivery.LoadReceipt{ManifestDigest: sourcecontract.Digest(b)})
	if err != nil {
		t.Fatal(err)
	}
	got, err := verifyAssistManifest(value, receipt)
	if err != nil || string(got) != string(b) {
		t.Fatal("manifest not bound to receipt", err)
	}
	if _, err = verifyAssistManifest(base64.RawStdEncoding.EncodeToString([]byte(strings.Replace(string(b), "run", "other", 1))), receipt); err == nil {
		t.Fatal("unverified manifest accepted")
	}
	if _, err = verifyAssistManifest("", receipt); err == nil {
		t.Fatal("missing manifest accepted")
	}
	root := t.TempDir()
	if err = writeHoldState(root, assistpatch.ManifestFile, b); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(root, assistpatch.ManifestFile))
	if err != nil || info.Mode().Perm() != 0444 {
		t.Fatal("manifest is unreadable to the authored main UID", info, err)
	}
	stored, err := os.ReadFile(filepath.Join(root, assistpatch.ManifestFile))
	if err != nil || string(stored) != string(b) {
		t.Fatal("private manifest unavailable", err)
	}
}
