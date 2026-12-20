package apicontract

type RunPatchArgs struct {
	ID         string `json:"id,omitempty" required:"true" desc:"Select the run whose assistance patch to read." sensitive:"false" position:"1"`
	Step       string `json:"step,omitempty" desc:"Select one current held step when several exist." sensitive:"false" position:"0"`
	SHA256     string `json:"sha256,omitempty" desc:"Bind this page to the complete patch digest returned by the first page." sensitive:"false" position:"0"`
	ByteOffset int64  `json:"byte_offset,omitempty" min:"0" desc:"Continue at next_byte_offset with the same sha256 and step." sensitive:"false" position:"0"`
	MaxBytes   int    `json:"max_bytes,omitempty" min:"0" max:"65536" default:"65536" desc:"Bound a patch page to at most 64 KiB." sensitive:"false" position:"0"`
}

type RunPatch struct {
	OtherOpenHolds string   `json:"other_open_holds,omitempty"`
	RunID          string   `json:"-"`
	BaseCommit     string   `json:"base_commit"`
	SHA256         string   `json:"sha256"`
	Version        int64    `json:"version"`
	Files          []string `json:"files"`
	Bytes          int64    `json:"bytes"`
	Complete       bool     `json:"complete"`
	Available      bool     `json:"available"`
	Patch          string   `json:"patch" sensitive:"false"`
	NextByteOffset *int64   `json:"next_byte_offset,omitempty"`
}
