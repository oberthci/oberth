package store

import (
	"database/sql"
	"errors"
	"github.com/oberthci/oberth/internal/publicerr"
	"strings"
	"testing"
)

func TestPayloadReadersRefuseInline(t *testing.T) {
	for _, tc := range []struct{ kind, body, path string }{
		{"admission", `{"workflow":{}}`, "admission.workflow"},
		{"admission", `{"source_bindings":[{"export":{}}]}`, "admission.source_bindings.[].export"},
		{"audit", `{"sources":[{"export":{}}]}`, "audit.sources.[].export"},
		{"receive", `{"Runs":[{"Actions":[{"details":"{\"sources\":[{\"export\":{}}]}"}]}]}`, "audit.sources.[].export"},
	} {
		t.Run(tc.kind+tc.path, func(t *testing.T) {
			s := testStore(t)
			tx, err := s.readers.BeginTx(t.Context(), &sql.TxOptions{ReadOnly: true})
			requireOK(t, err)
			defer func() { _ = tx.Rollback() }()
			_, err = resolvePayloadJSON(t.Context(), tx, []byte(tc.body), tc.kind)
			requireCode(t, err, publicerr.SchemaRefused)
			var problem *publicerr.Error
			if !errors.As(err, &problem) || !strings.Contains(problem.Detail, "Inline payload at "+tc.path) {
				t.Fatal("inline refusal lost its path", err)
			}
			requireRecordFormat(t, err, payloadRecord(tc.path))
		})
	}
}
