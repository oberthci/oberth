package model

// HoldCounts separates offer, opening and repair observations for one run.
type HoldCounts struct {
	StepEnds      map[string]string `json:"-" schema:"-"`
	StepEndCauses map[string]string `json:"-" schema:"-"`
	Offered       int               `json:"offered"`
	// Opened counts holds with a claim, look, exec or resume.
	Opened            int `json:"opened" desc:"Holds with a claim, look, exec or resume."`
	ExecPatchOrResume int `json:"exec_patch_or_resume"`
	PatchOrResume     int `json:"patch_or_resume"`
	Resumed           int `json:"resumed"`
	Failed            int `json:"failed"`
	Passed            int `json:"passed"`
}
