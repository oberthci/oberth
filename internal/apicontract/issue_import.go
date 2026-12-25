package apicontract

type IssueImportArgs struct {
	Upstream string `json:"upstream,omitempty" desc:"Map source upstreams/repos to this registered upstream; omit to keep source names." sensitive:"false" position:"0"`
	JSONL    string `json:"jsonl" desc:"Complete JSONL: count header, then that many issues or milestones." required:"true" sensitive:"true" position:"0"`
	DryRun   bool   `json:"dry_run,omitempty" desc:"Check complete file/conflicts; do not write." sensitive:"false" position:"0"`
}
