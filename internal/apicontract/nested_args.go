package apicontract

type RunCheckArgsFilesItem struct {
	Path    string `json:"path,omitempty" desc:"Repo-relative file or approved resource path." required:"true" sensitive:"false" position:"0"`
	Content string `json:"content,omitempty" desc:"Complete UTF-8 overlay file contents." required:"true" sensitive:"false" position:"0"`
}

type WorkflowCapabilityGrantArgsCapabilityResourceKindsItem struct {
	Actions    []string `json:"actions,omitempty" desc:"Allowed native operations for this kind." required:"true" maxItems:"4" minItems:"1" sensitive:"false" position:"0"`
	ApiVersion string   `json:"api_version,omitempty" desc:"Native API version including required group." required:"true" sensitive:"false" position:"0"`
	Kind       string   `json:"kind,omitempty" desc:"Resource category to read or change." required:"true" sensitive:"false" position:"0"`
}

type WorkflowCapabilityGrantArgsCapability struct {
	Namespace      string                                                   `json:"namespace,omitempty" desc:"Operator namespace for this execution." required:"true" sensitive:"false" position:"0"`
	ResourceKinds  []WorkflowCapabilityGrantArgsCapabilityResourceKindsItem `json:"resource_kinds,omitempty" desc:"Permitted native resource kinds and operations." maxItems:"32" sensitive:"false" position:"0"`
	ServiceAccount string                                                   `json:"service_account,omitempty" desc:"Service account the operator provides." required:"true" sensitive:"false" position:"0"`
}
