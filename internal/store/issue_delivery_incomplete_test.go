package store

import (
	"testing"
)

func TestDeliveryPromotionNamesBadFields(t *testing.T) {
	s := testStore(t)
	repo := atomicRepository(t, s)
	for _, value := range []string{
		`{}`,
		`{"source_ref":"main","target_ref":"release","result_sha":"r","base_sha":"b","source_sha":"s","batch_uncertain":"invalid"}`,
	} {
		tx, err := s.writer.BeginTx(t.Context(), nil)
		requireOK(t, err)
		_, err = tx.ExecContext(t.Context(), `INSERT INTO promotions(id,repo_id,revision,status,caller,value) VALUES('broken',?,1,'passed','{}',?)`, repo.ID, value)
		requireOK(t, err)
		_, err = deliveryPromotions(t.Context(), tx, []string{repo.Canonical}, nil)
		requireOK(t, tx.Rollback())
		requireRecordFormat(t, err, promotionRecord)
	}
}
