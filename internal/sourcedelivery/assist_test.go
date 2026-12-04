package sourcedelivery_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/sourcedelivery"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestAssistOverlayDeliveryReceipt(t *testing.T) {
	config := deliveryRulesConfig()
	manifest := []byte(`{"private":"metadata"}`)
	calls := 0
	var recorded sourcedelivery.LoadReceipt
	config.RecordSuccess = func(_ context.Context, _ sourcedelivery.Caller, _ time.Time, receipt sourcedelivery.LoadReceipt) error {
		recorded = receipt
		return nil
	}
	config.Overlay = func(_ context.Context, run sourcedelivery.Run, _ sourcecontract.Binding, stage sourcedelivery.Staged) (sourcedelivery.Staged, error) {
		calls++
		if run.PodUID != "caller-pod" {
			t.Fatal("delivery lacks physical Pod binding", run.PodUID)
		}
		_ = stage.Body.Close()
		return sourcedelivery.Staged{Body: io.NopCloser(strings.NewReader("overlay")), Bytes: 7, AssistManifest: manifest}, nil
	}
	auth := config.Authenticate
	config.Authenticate = func(ctx context.Context, token string) (sourcedelivery.Caller, error) {
		c, err := auth(ctx, token)
		c.Pod = &core.Pod{ObjectMeta: meta.ObjectMeta{UID: "caller-pod"}}
		return c, err
	}
	response := requestRulesSource(t, sourcedelivery.New(config), sourcecontract.Descriptor{Version: 1, Kind: sourcecontract.Main})
	raw, err := base64.RawURLEncoding.DecodeString(response.Header().Get(sourcedelivery.ReceiptTrailer))
	if err != nil {
		t.Fatal(err)
	}
	var receipt sourcedelivery.LoadReceipt
	if json.Unmarshal(raw, &receipt) != nil {
		t.Fatal("receipt missing")
	}
	if response.Code != http.StatusOK || response.Body.String() != "overlay" || calls != 1 || receipt.ManifestDigest != sourcecontract.Digest(manifest) || response.Header().Get(assistpatch.ManifestHeader) != base64.RawStdEncoding.EncodeToString(manifest) {
		t.Fatal("overlay or manifest not delivered and authenticated", response.Code, response.Body.String(), receipt)
	}
	if recorded.ManifestDigest != receipt.ManifestDigest {
		t.Fatal("server delivery record lost the authenticated manifest", recorded)
	}
	checkAssistOverlayUnavailable(t, config)
}

func checkAssistOverlayUnavailable(t *testing.T, config sourcedelivery.Config) {
	t.Helper()
	config.Overlay = func(context.Context, sourcedelivery.Run, sourcecontract.Binding, sourcedelivery.Staged) (sourcedelivery.Staged, error) {
		return sourcedelivery.Staged{}, assistpatch.Unavailable()
	}
	response := requestRulesSource(t, sourcedelivery.New(config), sourcecontract.Descriptor{Version: 1, Kind: sourcecontract.Main})
	if response.Code != 410 || !strings.Contains(response.Body.String(), "assist source unavailable") || response.Header().Get(sourcedelivery.ReceiptTrailer) != "" {
		t.Fatal("missing overlay became retry or C-only fallback", response.Code, response.Body.String())
	}
}
