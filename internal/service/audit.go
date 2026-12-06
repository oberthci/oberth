package service

import (
	"encoding/json"
	"strconv"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

// auditPage keeps the encoded records and cursor within the transport budget.
// A byte-limited page resumes before its last included record, just like a
// count-limited page; the first omitted record is never skipped.
func auditPage(rows []stateport.AuditRecord, limit int) (apicontract.AuditPage, error) {
	page := apicontract.AuditPage{Records: []apicontract.AuditRecord{}}
	recordBytes := 0
	for i, row := range rows {
		record := apicontract.AuditRecord{AuditAction: row.AuditAction, SHA256: row.SHA256, PreviousSHA256: row.PreviousSHA256}
		data, err := json.Marshal(record)
		if err != nil {
			return apicontract.AuditPage{}, err
		}
		cursor := strconv.FormatInt(row.ID, 10)
		next := cursor
		if i == len(rows)-1 && len(rows) < limit {
			next = ""
		}
		envelope, _ := json.Marshal(apicontract.AuditPage{Records: []apicontract.AuditRecord{}, NextCursor: next})
		if len(envelope)+recordBytes+len(data) > apicontract.ResponseBytes {
			if len(page.Records) == 0 {
				problem := publicerr.New(publicerr.Unavailable, "Audit record exceeds the reply limit.", "Read this record with SQLite from a verified, restored backup; follow the commands below.", nil)
				problem.Context = []string{
					"Audit record: " + cursor,
					`sqlite3 -readonly <database> 'SELECT * FROM audit WHERE id = ` + cursor + `;'`,
					`Resolve any $payload references: SELECT value FROM payloads WHERE digest = '<digest>';`,
				}
				return apicontract.AuditPage{}, problem
			}
			return page, nil
		}
		page.Records = append(page.Records, record)
		page.NextCursor = next
		recordBytes += len(data) + 1 // Include the separator before the next record.
	}
	return page, nil
}
