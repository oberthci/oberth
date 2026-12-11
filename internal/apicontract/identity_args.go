package apicontract

type AccessAllowArgs struct {
	Identity string `json:"identity,omitempty" desc:"Name the uplink receiving this exact repository release delegation." sensitive:"false" position:"0"`

	Producer string `json:"producer,omitempty" desc:"Select the canonical producer repository whose exact commits the consumer may pin." sensitive:"false" position:"0"`

	DefaultBranchOnly bool   `json:"default_branch_only,omitempty" desc:"Restrict a stored secret or projected identity to default-branch runs with fresh forge proof." sensitive:"false" position:"0"`
	Audience          string `json:"audience,omitempty" desc:"Select the projected identity token audience approved for this workflow step." sensitive:"false" position:"0"`
	Claim             string `json:"claim,omitempty" desc:"Literal approved volume claim for this repository and tier." sensitive:"false" position:"0"`
	Kind              string `json:"kind,omitempty" desc:"Resource category to read or change." sensitive:"false" position:"0"`
	Repo              string `json:"repo,omitempty" desc:"Visible repository: bare name or upstream/organization/name." required:"true" format:"repo" sensitive:"false" position:"1"`
	Secret            string `json:"secret,omitempty" desc:"Exact approved secret path for the workflow and step." sensitive:"false" position:"0"`
	Step              string `json:"step,omitempty" desc:"Authored step name or unambiguous native identity from the run." sensitive:"false" position:"0"`
	Tier              string `json:"tier,omitempty" desc:"Grant trust tier: CI or release." sensitive:"false" position:"0"`
	Workflow          string `json:"workflow,omitempty" desc:"Exact repository-relative workflow file for the grant." sensitive:"false" position:"0"`
	Reason            string `json:"reason,omitempty" desc:"Audit reason for this action." sensitive:"false" position:"0"`
}

type AccessDismissArgs struct {
	Repo     string `json:"repo,omitempty" desc:"Visible repository: bare name or upstream/organization/name." required:"true" format:"repo" sensitive:"false" position:"0"`
	Secret   string `json:"secret,omitempty" desc:"Exact approved secret path for the workflow and step." required:"true" sensitive:"false" position:"0"`
	Step     string `json:"step,omitempty" desc:"Authored step name or unambiguous native identity from the run." required:"true" sensitive:"false" position:"0"`
	Workflow string `json:"workflow,omitempty" desc:"Exact repository-relative workflow file for the grant." required:"true" sensitive:"false" position:"0"`
	Reason   string `json:"reason,omitempty" desc:"Audit reason for this action." sensitive:"false" position:"0"`
}

type AccessListArgs struct {
	Claim   string `json:"claim,omitempty" desc:"Literal approved volume claim for this repository and tier." sensitive:"false" position:"0"`
	Kind    string `json:"kind,omitempty" desc:"Resource category to read or change." sensitive:"false" position:"0"`
	Pending bool   `json:"pending,omitempty" desc:"Include observed declarations that still need an operator grant." sensitive:"false" position:"0"`
	Repo    string `json:"repo,omitempty" desc:"Visible repository: bare name or upstream/organization/name." format:"repo" sensitive:"false" position:"0"`
	Revoked bool   `json:"revoked,omitempty" desc:"Include revoked grants in the authorized result." sensitive:"false" position:"0"`
	Tier    string `json:"tier,omitempty" desc:"Grant trust tier: CI or release." sensitive:"false" position:"0"`
}

type AccessRevokeArgs struct {
	GrantID  string `json:"grant_id,omitempty" desc:"Revoke the exact saved grant ID from access list; omit kind and tuple selectors." sensitive:"false" position:"0"`
	Identity string `json:"identity,omitempty" desc:"Name the uplink receiving this exact repository release delegation." sensitive:"false" position:"0"`

	Producer string `json:"producer,omitempty" desc:"Select the canonical producer repository whose exact commits the consumer may pin." sensitive:"false" position:"0"`

	Audience string `json:"audience,omitempty" desc:"Select the projected identity token audience approved for this workflow step." sensitive:"false" position:"0"`
	Claim    string `json:"claim,omitempty" desc:"Literal approved volume claim for this repository and tier." sensitive:"false" position:"0"`
	Kind     string `json:"kind,omitempty" desc:"Resource category to read or change." sensitive:"false" position:"0"`
	Repo     string `json:"repo,omitempty" desc:"Visible repository: bare name or upstream/organization/name." required:"true" format:"repo" sensitive:"false" position:"1"`
	Secret   string `json:"secret,omitempty" desc:"Exact approved secret path for the workflow and step." sensitive:"false" position:"0"`
	Step     string `json:"step,omitempty" desc:"Authored step name or unambiguous native identity from the run." sensitive:"false" position:"0"`
	Tier     string `json:"tier,omitempty" desc:"Grant trust tier: CI or release." sensitive:"false" position:"0"`
	Workflow string `json:"workflow,omitempty" desc:"Exact repository-relative workflow file for the grant." sensitive:"false" position:"0"`
	Reason   string `json:"reason,omitempty" desc:"Audit reason for this action." sensitive:"false" position:"0"`
}

type AdminAccessListArgs struct {
}

type AdminAuditRecordArgs struct {
	Action  string            `json:"action,omitempty" desc:"Lifecycle operation or repair action." required:"true" sensitive:"false" position:"1"`
	Details map[string]string `json:"details,omitempty" desc:"Supply only public scalar lifecycle receipt facts; credentials and raw dependency errors do not belong here." sensitive:"false" position:"0"`
	Reason  string            `json:"reason,omitempty" desc:"Audit reason for this action." sensitive:"false" position:"0"`
}

type AdminIdleArgs struct {
}

type AdminPublicIdentityArgs struct {
	Name string `json:"name,omitempty" desc:"Registered upstream or public identity name." required:"true" sensitive:"false" position:"1"`
}

type AdminReadinessArgs struct {
}

type AdminVersionArgs struct {
}

type ClientRenewArgs struct {
	CSR    string `json:"csr,omitempty" desc:"Supply a public certificate request generated with the matching local private key." required:"true" sensitive:"false" position:"1"`
	TTL    string `json:"ttl,omitempty" desc:"Select the requested credential lifetime within the issuer policy." sensitive:"false" position:"0"`
	Reason string `json:"reason,omitempty" desc:"Audit reason for this action." sensitive:"false" position:"0"`
}

type RepoAddArgs struct {
	DedicatedKey  bool   `json:"dedicated_key,omitempty" desc:"Generate a server-owned SSH deploy key for this repository only." sensitive:"false" position:"0"`
	DefaultBranch string `json:"default_branch,omitempty" desc:"Name the default branch for the repository mapping; omission uses the configured default." sensitive:"false" position:"0"`
	Repo          string `json:"repo,omitempty" desc:"Visible repository: bare name or upstream/organization/name." required:"true" format:"repo" sensitive:"false" position:"0"`
	Upstream      string `json:"upstream,omitempty" desc:"Registered upstream owning the repository or issue." required:"true" sensitive:"false" position:"0"`
	Reason        string `json:"reason,omitempty" desc:"Audit reason for this action." sensitive:"false" position:"0"`
}

type RepoArchiveArgs struct {
	Repo   string `json:"repo,omitempty" desc:"Visible repository: bare name or upstream/organization/name." required:"true" format:"repo" sensitive:"false" position:"1"`
	Reason string `json:"reason,omitempty" desc:"Audit reason for this action." sensitive:"false" position:"0"`
}

type RepoKeyShowArgs struct {
	Repo   string `json:"repo,omitempty" desc:"Select the repository whose public SSH identity is read or changed." required:"true" format:"repo" sensitive:"false" position:"1"`
	Reason string `json:"reason,omitempty" desc:"Explain why this identity action is requested for the audit record." sensitive:"false" position:"0"`
}

type RepoKeyRotateArgs RepoKeyShowArgs
type RepoKeyRemoveArgs RepoKeyShowArgs

type RepoListArgs struct {
	NamesOnly  bool   `json:"names_only,omitempty" desc:"Read repository names and archive state without Git facts or latest runs." sensitive:"false" position:"0"`
	Repo       string `json:"repo,omitempty" desc:"Read facts for one visible repository." format:"repo" sensitive:"false" position:"0"`
	Archived   string `json:"archived,omitempty" desc:"Choose whether archived repository mappings are excluded, included or selected alone." sensitive:"false" position:"0"`
	RecentRuns bool   `json:"recent_runs,omitempty" desc:"Add each repository's last 20 runs, oldest first, with status, ref and time." sensitive:"false" position:"0"`
}

type RepoRemoveArgs struct {
	Repo   string `json:"repo,omitempty" desc:"Visible repository: bare name or upstream/organization/name." required:"true" format:"repo" sensitive:"false" position:"1"`
	Reason string `json:"reason,omitempty" desc:"Audit reason for this action." sensitive:"false" position:"0"`
}

type RepoUnarchiveArgs struct {
	Repo   string `json:"repo,omitempty" desc:"Visible repository: bare name or upstream/organization/name." required:"true" format:"repo" sensitive:"false" position:"1"`
	Reason string `json:"reason,omitempty" desc:"Audit reason for this action." sensitive:"false" position:"0"`
}

type RepoVerifyArgs struct {
	Repo string `json:"repo,omitempty" desc:"Visible repository: bare name or upstream/organization/name." required:"true" format:"repo" sensitive:"false" position:"1"`
}

type UplinkAddArgs struct {
	Admin        bool     `json:"admin,omitempty" desc:"Request administrator authority only when the authenticated operator may grant it." sensitive:"false" position:"0"`
	BearerDigest string   `json:"bearer_digest,omitempty" desc:"Activate the SHA256 digest of a bearer already generated and retained by the caller." sensitive:"false" position:"0"`
	CSR          string   `json:"csr,omitempty" desc:"Supply a public certificate request generated with the matching local private key." sensitive:"false" position:"0"`
	Identity     string   `json:"identity,omitempty" desc:"Approved uplink identity, not a local file path." required:"true" sensitive:"false" position:"0"`
	Scope        []string `json:"scope,omitempty" desc:"Required upstreams or exact repositories; [\":push\",\"upstream/organization/name\"] limits to push and CI reads; [\"*\"] grants all repositories." maxItems:"128" sensitive:"false" position:"0"`
	SshPublicKey string   `json:"ssh_public_key,omitempty" desc:"Supply a public SSH key for Git pushes; omit it for a browser-only bearer." sensitive:"false" position:"0"`
	TTL          string   `json:"ttl,omitempty" desc:"Select the requested credential lifetime within the issuer policy." sensitive:"false" position:"0"`
	Reason       string   `json:"reason,omitempty" desc:"Audit reason for this action." sensitive:"false" position:"0"`
}

type UplinkCertArgs struct {
	CSR         string `json:"csr,omitempty" desc:"Supply a public certificate request generated with the matching local private key." required:"true" sensitive:"false" position:"0"`
	Fingerprint string `json:"fingerprint,omitempty" desc:"Exact registered SSH key fingerprint." sensitive:"false" position:"0"`
	Identity    string `json:"identity,omitempty" desc:"Approved uplink identity, not a local file path." required:"true" sensitive:"false" position:"0"`
	TTL         string `json:"ttl,omitempty" desc:"Select the requested credential lifetime within the issuer policy." sensitive:"false" position:"0"`
	Reason      string `json:"reason,omitempty" desc:"Audit reason for this action." sensitive:"false" position:"0"`
}

type UplinkInviteArgs struct {
	Expires      string   `json:"expires,omitempty" desc:"Select the requested expiry within the configured policy lifetime." sensitive:"false" position:"0"`
	Identity     string   `json:"identity,omitempty" desc:"Approved uplink identity, not a local file path." required:"true" sensitive:"false" position:"0"`
	Scope        []string `json:"scope,omitempty" desc:"Required upstreams or exact repositories; [\":push\",\"upstream/organization/name\"] limits to push and CI reads; [\"*\"] grants all repositories." sensitive:"false" position:"0"`
	SecretDigest string   `json:"secret_digest,omitempty" desc:"Supply the digest of the random invitation secret generated and retained locally." required:"true" sensitive:"false" position:"0"`
	ServerURL    string   `json:"server_url,omitempty" desc:"Bind the invitation to the public HTTPS MCP endpoint the recipient will use." required:"true" sensitive:"false" position:"0"`
	Reason       string   `json:"reason,omitempty" desc:"Audit reason for this action." sensitive:"false" position:"0"`
}

type UplinkListArgs struct {
}

type UplinkRevokeArgs struct {
	Fingerprint string `json:"fingerprint,omitempty" desc:"Exact registered SSH key fingerprint." sensitive:"false" position:"0"`
	Identity    string `json:"identity,omitempty" desc:"Approved uplink identity, not a local file path." required:"true" sensitive:"false" position:"1"`
	Reason      string `json:"reason,omitempty" desc:"Audit reason for this action." sensitive:"false" position:"0"`
}

type UplinkRotateArgs struct {
	Fingerprint            string `json:"fingerprint,omitempty" desc:"Exact registered SSH key fingerprint." required:"true" sensitive:"false" position:"0"`
	Identity               string `json:"identity,omitempty" desc:"Approved uplink identity, not a local file path." required:"true" sensitive:"false" position:"0"`
	ReplacementFingerprint string `json:"replacement_fingerprint,omitempty" desc:"Select an already registered replacement key with the same approved identity and scope." required:"true" sensitive:"false" position:"0"`
	Reason                 string `json:"reason,omitempty" desc:"Audit reason for this action." sensitive:"false" position:"0"`
}

type UplinkScopeArgs struct {
	Fingerprint string     `json:"fingerprint,omitempty" desc:"Exact registered SSH key fingerprint." sensitive:"false" position:"0"`
	Identity    string     `json:"identity,omitempty" desc:"Approved uplink identity, not a local file path." required:"true" sensitive:"false" position:"0"`
	Scope       *[]*string `json:"scope,omitempty" desc:"Required upstreams or exact repositories; [\":push\",\"upstream/organization/name\"] limits to push and CI reads; [\"*\"] grants all repositories." required:"true" maxItems:"128" sensitive:"false" position:"0"`
	Reason      string     `json:"reason,omitempty" desc:"Audit reason for this action." sensitive:"false" position:"0"`
}

type UpstreamAddArgs struct {
	BaseURL                 string `json:"base_url,omitempty" desc:"Supply the upstream repository namespace URL; local paths and command strings are not accepted." required:"true" sensitive:"false" position:"0"`
	CheckRepo               string `json:"check_repo,omitempty" desc:"Probe this repository with the configured upstream identity." sensitive:"false" position:"0"`
	DedicatedKey            bool   `json:"dedicated_key,omitempty" desc:"Use a dedicated upstream identity instead of the shared server identity." sensitive:"false" position:"0"`
	ExpectedHostFingerprint string `json:"expected_host_fingerprint,omitempty" desc:"Confirm the expected remote host key before accepting the upstream binding." sensitive:"false" position:"0"`
	Name                    string `json:"name,omitempty" desc:"Registered upstream or public identity name." required:"true" sensitive:"false" position:"0"`
	NoWait                  bool   `json:"no_wait,omitempty" desc:"Return after registration instead of waiting for an upstream probe." sensitive:"false" position:"0"`
	Repin                   bool   `json:"repin,omitempty" desc:"Explicitly replace the stored host-key pin after verifying the new fingerprint." sensitive:"false" position:"0"`
	Reason                  string `json:"reason,omitempty" desc:"Audit reason for this action." sensitive:"false" position:"0"`
}

type UpstreamListArgs struct {
	Check bool `json:"check,omitempty" desc:"Probe registered upstream access as part of this read." sensitive:"false" position:"0"`
}

type UpstreamProvideKeyArgs struct {
	DedicatedKey bool   `json:"dedicated_key,omitempty" desc:"Require an upstream registered with a dedicated identity." sensitive:"false" position:"0"`
	Name         string `json:"name,omitempty" desc:"Registered upstream or public identity name." required:"true" sensitive:"false" position:"0"`
	PrivateKey   string `json:"private_key,omitempty" desc:"Import private key text through this authenticated body only; never use a key filename." required:"true" sensitive:"true" position:"0"`
	Reason       string `json:"reason,omitempty" desc:"Audit reason for this action." sensitive:"false" position:"0"`
	Shared       bool   `json:"shared,omitempty" desc:"Confirm replacement of the shared identity for every upstream using it." sensitive:"false" position:"0"`
}

type UpstreamRemoveArgs struct {
	Name   string `json:"name,omitempty" desc:"Registered upstream or public identity name." required:"true" sensitive:"false" position:"1"`
	Reason string `json:"reason,omitempty" desc:"Audit reason for this action." sensitive:"false" position:"0"`
}

type WorkflowCapabilityGetArgs struct {
	Repo string `json:"repo,omitempty" desc:"Visible repository: bare name or upstream/organization/name." required:"true" format:"repo" sensitive:"false" position:"1"`
}

type WorkflowCapabilityGrantArgs struct {
	Capability WorkflowCapabilityGrantArgsCapability `json:"capability,omitempty" desc:"Describe the operator-owned namespace, service account and allowed native API operations." required:"true" sensitive:"false" position:"0"`
	Repo       string                                `json:"repo,omitempty" desc:"Visible repository: bare name or upstream/organization/name." required:"true" format:"repo" sensitive:"false" position:"0"`
	Reason     string                                `json:"reason,omitempty" desc:"Audit reason for this action." sensitive:"false" position:"0"`
}

type WorkflowCapabilityRevokeArgs struct {
	Repo   string `json:"repo,omitempty" desc:"Visible repository: bare name or upstream/organization/name." required:"true" format:"repo" sensitive:"false" position:"1"`
	Reason string `json:"reason,omitempty" desc:"Audit reason for this action." sensitive:"false" position:"0"`
}
