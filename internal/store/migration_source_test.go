package store

import (
	"bytes"
	"fmt"
	"os"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestMigrationRejectsDamagedSourceWithoutChangingBytes(t *testing.T) {
	for _, number := range []int{16, 17} {
		t.Run(fmt.Sprint(number), func(t *testing.T) { assertDamagedSourceUnchanged(t, number, false) })
	}
	t.Run("interrupted-17", func(t *testing.T) { assertDamagedSourceUnchanged(t, 17, true) })
}

func assertDamagedSourceUnchanged(t *testing.T, number int, interrupted bool) {
	t.Helper()
	path, _ := migrationFixturePath(t, number)
	db := pool(path, "rw", testOptions(), 1)
	if interrupted {
		execute(t, db, payloadSchema)
		_, err := payloadBatch(t.Context(), db, payloadColumn{"audit", "details", "audit"}, 0)
		requireOK(t, err)
	}
	tx, err := db.BeginTx(t.Context(), nil)
	requireOK(t, err)
	requireOK(t, corruptMigrationAudit(t.Context(), tx, "hash"))
	requireOK(t, tx.Commit())
	requireOK(t, db.Close())
	before, err := os.ReadFile(path)
	requireOK(t, err)
	for range 2 {
		s, err := Open(t.Context(), path, testOptions())
		if s != nil {
			requireOK(t, s.Close())
		}
		requireCode(t, err, publicerr.SchemaRefused)
		after, err := os.ReadFile(path)
		requireOK(t, err)
		if !bytes.Equal(before, after) {
			t.Fatal("damaged source was changed before refusal")
		}
	}
	db = pool(path, "ro", testOptions(), 1)
	defer func() { requireOK(t, db.Close()) }()
	requireOK(t, checkProtocol(t.Context(), db, stateport.Options{Schema: number, Protocol: testOptions().Protocol}))
	layout, err := currentSchema().layout(number)
	requireOK(t, err)
	if interrupted {
		layout = baseline18
	}
	requireOK(t, checkLayout(t.Context(), db, layout))
}
