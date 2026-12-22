package argoworkflow

import "github.com/oberthci/oberth/internal/admissioncontract"

// RestoreAdmission reconstructs an already admitted value from trusted durable
// state, without fresh preparation. Both stored digests must match its contents.
func RestoreAdmission(v admissioncontract.PreparedView) (*admissioncontract.PreparedAdmission, error) {
	p, err := admissioncontract.Seal(v)
	if err != nil {
		return nil, err
	}
	sealed := p.View()
	if v.Digest != sealed.Digest || v.SpecDigest != sealed.SpecDigest {
		return nil, &admissioncontract.SealError{Path: "seal"}
	}
	return p, nil
}
