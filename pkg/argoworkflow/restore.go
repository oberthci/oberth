package argoworkflow

import "github.com/oberthci/oberth/internal/admissioncontract"

// RestoreAdmission reconstructs an already admitted value from trusted durable
// state, without fresh preparation. Both stored digests must match its contents.
func RestoreAdmission(v admissioncontract.PreparedView) (*admissioncontract.PreparedAdmission, error) {
	p, err := admissioncontract.Seal(v)
	if err != nil {
		return nil, err
	}
	if !p.MatchesDigests(v) {
		return nil, &admissioncontract.SealError{Path: "seal"}
	}
	return p, nil
}
