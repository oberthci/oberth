package store

import "testing"

// This is the LogProtection boundary used once by run_get and each run_logs
// page. Both versions use the gate's fixture at the live delivery count.
func BenchmarkProofLogProtectionRead(b *testing.B) {
	s := benchmarkStore(b)
	ids := proofReadProofSeed(b, s, 1750, 604)
	var count int
	if err := s.readers.QueryRowContext(b.Context(), `SELECT count(*) FROM publications WHERE status='delivered'`).Scan(&count); err != nil {
		b.Fatal(err)
	}
	if count < 600 {
		b.Fatalf("only %d deliveries", count)
	}
	for _, tc := range []struct{ name, id string }{{"oldmain", ids.oldMain}, {"branchhead", ids.branchHead}, {"promoted", ids.promotedSource}} {
		b.Run(tc.name, func(b *testing.B) {
			for b.Loop() {
				if _, err := s.LogProtection(b.Context(), tc.id); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
