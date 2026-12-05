package store

import (
	"database/sql"
	"testing"
)

// Instrument every reader pool, including data_version validation, with one
// counter and the normal connection-local prepared-statement cache.
func meterServerReaders(b testing.TB, s *Store) *statementMeter {
	b.Helper()
	meter := new(statementMeter)
	for _, pool := range []**sql.DB{&s.readers, &s.authReaders, &s.auditReaders, &s.idle} {
		old := *pool
		*pool = sql.OpenDB(readerConnector{driver: meteredReaderDriver{Driver: old.Driver(), meter: meter}, dsn: "file:" + s.path + "?mode=ro&_pragma=query_only(1)"})
		(*pool).SetMaxOpenConns(1)
		(*pool).SetMaxIdleConns(1)
		if e := old.Close(); e != nil {
			b.Fatal(e)
		}
	}
	if e := s.timing.page.Close(); e != nil {
		b.Fatal(e)
	}
	var e error
	s.timing.page, e = s.readers.PrepareContext(b.Context(), timingPageQuery)
	if e != nil {
		b.Fatal(e)
	}
	return meter
}
