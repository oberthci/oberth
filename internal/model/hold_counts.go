package model

// HoldCounts separates offer, opening and repair observations for one run.
type HoldCounts struct {
	Offered           int `json:"offered"`
	Opened            int `json:"opened"`
	ExecPatchOrResume int `json:"exec_patch_or_resume"`
	PatchOrResume     int `json:"patch_or_resume"`
	Resumed           int `json:"resumed"`
	Passed            int `json:"passed"`
}
