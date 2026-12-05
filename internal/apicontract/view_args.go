package apicontract

type Empty struct{}

// UpstreamViewArgs narrows an HTTP read without changing tool arguments.
type UpstreamViewArgs struct {
	Upstreams *string `json:"upstreams,omitempty" desc:"Select comma-separated upstream names, empty for none, or * for all authorized upstreams." sensitive:"false" position:"0"`
}
type IssueListViewArgs struct {
	WorkspaceMilestone int64 `json:"workspace_milestone,omitempty" desc:"Read progress only for this milestone." min:"0" sensitive:"false" position:"0"`
	Workspace          bool  `json:"workspace,omitempty" desc:"Include milestone progress and omit milestone records from the issue rows." sensitive:"false" position:"0"`
	Unassigned         bool  `json:"unassigned,omitempty" desc:"Show issues without a milestone." sensitive:"false" position:"0"`
	IssueListArgs
	UpstreamViewArgs
}
type IDArgs struct {
	ID string `json:"id" required:"true" desc:"Select the exact authorized run ID." sensitive:"false" position:"1"`
}
type ContainerArgs struct {
	Raw        bool    `json:"raw,omitempty" desc:"Retained bytes only; omit live previews." sensitive:"false" position:"0"`
	ID         string  `json:"id" required:"true" desc:"Select the authorized run ID." sensitive:"false" position:"0"`
	NodeID     string  `json:"node_id" required:"true" desc:"Select the native node from the container inventory." sensitive:"false" position:"0"`
	Container  string  `json:"container" required:"true" desc:"Select the native container from the inventory." sensitive:"false" position:"0"`
	Follow     bool    `json:"follow,omitempty" desc:"Continue observing bytes until the source ends." sensitive:"false" position:"0"`
	Pattern    *string `json:"pattern,omitempty" desc:"Filter retained lines by a regular expression." maxBytes:"512" sensitive:"false" position:"0"`
	Context    *int    `json:"context,omitempty" desc:"Include this many neighboring lines per matching line." min:"0" max:"50" sensitive:"false" position:"0"`
	Offset     *int    `json:"offset,omitempty" desc:"Skip this many matching or retained lines in the window." min:"0" sensitive:"false" position:"0"`
	ByteOffset *int64  `json:"byte_offset,omitempty" desc:"Continue from the preceding retained-byte cursor." min:"0" sensitive:"false" position:"0"`
	Limit      *int    `json:"limit,omitempty" desc:"Bound the number of matching or retained lines." min:"0" sensitive:"false" position:"0"`
	Tail       *bool   `json:"tail,omitempty" desc:"Read backward from the retained end when requested." sensitive:"false" position:"0"`
}
