package apicontract

type Empty struct{}

// UpstreamViewArgs narrows an HTTP read without changing tool arguments.
type UpstreamViewArgs struct {
	Query     string   `json:"query,omitempty" desc:"Filter run ID, commit, repository and branch; case insensitive." sensitive:"false" position:"0"`
	Latest    bool     `json:"latest,omitempty" desc:"Count the latest run per branch or tag." sensitive:"false" position:"0"`
	Repos     []string `json:"repos,omitempty" desc:"Select authorized repositories; repeat to select a set." maxItems:"32" sensitive:"false" position:"0"`
	Until     string   `json:"until,omitempty" desc:"Exclude runs created at or after this RFC3339 instant." sensitive:"false" position:"0"`
	Since     string   `json:"since,omitempty" desc:"Include runs created at or after this RFC3339 instant." sensitive:"false" position:"0"`
	ByRepo    bool     `json:"by_repo,omitempty" desc:"Include complete authorized counts grouped by repository." sensitive:"false" position:"0"`
	Held      bool     `json:"held,omitempty" desc:"Count runs with an open hold cycle." sensitive:"false" position:"0"`
	Repo      string   `json:"repo,omitempty" desc:"Narrow to an authorized repository." format:"repo" sensitive:"false" position:"0"`
	Ref       string   `json:"ref,omitempty" desc:"Narrow to an exact reference." sensitive:"false" position:"0"`
	Upstreams *string  `json:"upstreams,omitempty" desc:"Select comma-separated upstream names, empty for none, or * for all authorized upstreams." sensitive:"false" position:"0"`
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
