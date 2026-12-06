package service

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestAuditPageExactEncodedBudget(t *testing.T) {
	for limit, cursor := range map[int]string{1: "42", 2: ""} {
		row := stateport.AuditRecord{AuditAction: model.AuditAction{ID: 42}}
		record, _ := json.Marshal(apicontract.AuditRecord{AuditAction: row.AuditAction})
		envelope, _ := json.Marshal(apicontract.AuditPage{Records: []apicontract.AuditRecord{}, NextCursor: cursor})
		row.Details = strings.Repeat("x", apicontract.ResponseBytes-len(record)-len(envelope))
		page, err := auditPage([]stateport.AuditRecord{row}, limit)
		data, _ := json.Marshal(page)
		if err != nil || len(data) != apicontract.ResponseBytes || len(page.Records) != 1 || page.NextCursor != cursor {
			t.Fatal("exact budget record did not fit", len(data), page.NextCursor, err)
		}
		row.Details += "x"
		_, err = auditPage([]stateport.AuditRecord{row}, limit)
		var problem *publicerr.Error
		if !errors.As(err, &problem) || problem.Reason() != "Audit record exceeds the reply limit." || !strings.Contains(problem.Error(), "Audit record: 42") {
			t.Fatal("one extra encoded byte did not name the oversized record", err)
		}
	}
}

func TestAuditPageCountsJSONEscapingAndCursor(t *testing.T) {
	rows := []stateport.AuditRecord{
		{AuditAction: model.AuditAction{ID: 9, Details: strings.Repeat("<", apicontract.ResponseBytes/12)}},
		{AuditAction: model.AuditAction{ID: 4, Details: strings.Repeat("<", apicontract.ResponseBytes/12)}},
	}
	page, err := auditPage(rows, 50)
	data, _ := json.Marshal(page)
	if err != nil || len(page.Records) != 1 || page.Records[0].ID != 9 || page.NextCursor != "9" || len(data) > apicontract.ResponseBytes {
		t.Fatal("escaped records were not byte-paged", len(page.Records), page.NextCursor, len(data), err)
	}
	page, err = auditPage(rows[1:], 50)
	if err != nil || len(page.Records) != 1 || page.Records[0].ID != 4 || page.NextCursor != "" {
		t.Fatal("final short page did not finish", page.NextCursor, err)
	}
	page, err = auditPage(nil, 50)
	data, _ = json.Marshal(page)
	if err != nil || string(data) != `{"records":[]}` {
		t.Fatal("empty audit page changed", string(data), err)
	}
}
