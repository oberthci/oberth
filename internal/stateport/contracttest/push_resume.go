package contracttest

import (
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func checkPushResumeFallbackReceipt(t *testing.T, f RunFixture) {
	b := batchFor(t, f, RunCase{ID: "fallback"})
	b.Runs[0].Request.ResumeFallback = "pipeline changed; full run"
	b.Runs[0].Request.ResumeFallbackDetail = "execution differs: spec.entrypoint"
	result, err := f.Port.AcceptBatch(t.Context(), b)
	mustRun(t, err)
	if !result.Fresh || len(result.Runs) != 1 || result.Runs[0].Origin.ResumeFallback != b.Runs[0].Request.ResumeFallback || result.Runs[0].Origin.HasAssistance() || result.Runs[0].Origin.ResumeFallbackDetail != b.Runs[0].Request.ResumeFallbackDetail {
		t.Fatal("fallback changed evidence or lost its receipt", result)
	}
	replay, err := f.Port.AcceptedRuns(t.Context(), b.ReceiveID)
	mustRun(t, err)
	if len(replay) != 1 || replay[0].Origin.ResumeFallback != b.Runs[0].Request.ResumeFallback || replay[0].Origin.ResumeFallbackDetail != b.Runs[0].Request.ResumeFallbackDetail {
		t.Fatal("replay lost fallback", replay)
	}
	b.Runs[0].Request.ResumeFallbackDetail = "execution differs: spec.arguments"
	_, err = f.Port.AcceptBatch(t.Context(), b)
	runCode(t, err, publicerr.Conflict)
	b.Runs[0].Request.ResumeFallbackDetail = "execution differs: spec.entrypoint"
	b.Runs[0].Request.ResumeFallback = "resume window ended; full run"
	_, err = f.Port.AcceptBatch(t.Context(), b)
	runCode(t, err, publicerr.Conflict)
}
