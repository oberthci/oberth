package store

import "testing"

func BenchmarkProofLogReadOneRepository(b *testing.B) {
	for _, count := range []int{40, 400} {
		name := "40"
		if count == 400 {
			name = "400"
		}
		b.Run(name, func(b *testing.B) {
			s, ids := proofReadOneRepository(b, count)
			for _, subject := range []struct{ name, id string }{{"finished", ids.oldMain}, {"review", ids.branchHead}, {"promoted", ids.promotedSource}} {
				b.Run(subject.name, func(b *testing.B) {
					for b.Loop() {
						if _, err := s.LogProtection(b.Context(), subject.id); err != nil {
							b.Fatal(err)
						}
					}
				})
			}
		})
	}
}
