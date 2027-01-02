package admissioncontract

import (
	"context"
	"encoding/json"
	core "k8s.io/api/core/v1"
	"time"

	wfv1 "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"

	"github.com/oberthci/oberth/internal/identityname"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/runtimeconfig"
	"github.com/oberthci/oberth/internal/sourcecontract"
)

type PrepareRequest struct {
	Notify          model.ScheduleNotify                   `json:"schedule_notify,omitzero"`
	Mode            Mode                                   `json:"mode"`
	Repository      string                                 `json:"repo"`
	RunID           string                                 `json:"run_id"`
	Ref             string                                 `json:"ref"`
	ObjectSHA       string                                 `json:"object_sha"`
	CommitSHA       string                                 `json:"commit_sha"`
	Trigger         model.RunTrigger                       `json:"trigger"`
	ScheduleEntry   string                                 `json:"schedule_entry"`
	ScheduledChild  bool                                   `json:"scheduled_child,omitempty"`
	ScheduleFileSet bool                                   `json:"schedule_file_set,omitempty"`
	SelectedFile    string                                 `json:"selected_file"`
	FileBlob        string                                 `json:"file_blob"`
	Document        []byte                                 `json:"document"`
	Defaults        runtimeconfig.WorkflowDefaultsSnapshot `json:"defaults"`
	Templates       []TemplateSnapshot                     `json:"templates"`
	SourceReceipt   sourcecontract.Receipt                 `json:"source_receipt"`
	IdentityRequest IdentityRequest                        `json:"identity_request"`
	Grants          []GrantEvidence                        `json:"grants"`
}

// ScheduleParent identifies preparation of a reusable schedule without starting a run.
func ScheduleParent(mode Mode, trigger model.RunTrigger) bool {
	return mode == ModeInspect && trigger == model.TriggerSchedule
}

// ClusterReference names one literal class used by admitted native work.
// Path identifies the native carrier of the cluster-scoped object.
type ClusterReference struct {
	Kind, Name, Path string
}

type PrepareHooks struct {
	// Positive hold windows enable deadline advice for an assisted pipeline.
	HoldTTL       time.Duration
	HoldNoticeTTL time.Duration
	// CheckReference performs a caller-visible read only; it never creates objects.
	CheckReference func(context.Context, ClusterReference) error
	// SourceModes reads committed main-source modes in one batch. Nil omits advice.
	SourceModes func(context.Context, []string) map[string]uint32
	// TypicalCPU supplies median observed cores by step name; absence omits advice.
	TypicalCPU func(context.Context, []string) map[string]float64
	// NodeAllocatable reads cached maxima, without native I/O. Missing evidence omits resource advisories.
	NodeAllocatable func() core.ResourceList
	// PlacementNodes supplies live per-node evidence for workspace placement.
	// An empty result omits placement; it does not establish a capacity refusal.
	PlacementNodes func() []*core.Node
	// BoundVolume reads one granted mounted claim; nil means no existing binding.
	BoundVolume func(context.Context, string) (*core.PersistentVolume, error)
	// OfflineValidation defers installation-dependent checks for the local CLI.
	OfflineValidation bool
	// InspectTemplate observes detached local templates after successful offline validation.
	InspectTemplate func(wfv1.Template)
	// LoginAudience is supplied by native delivery when configured.
	LoginAudience string
	// ReleaseFacts reads server evidence after authored admission checks.
	ReleaseFacts func(context.Context) (ReleaseFacts, error)
	// PrepareSources decides distinct pins together before BindSource consumes
	// their evidence. Refusals are returned by BindSource at each declaration.
	// Prepared pins bind without I/O, even after the context ends.
	PrepareSources func(context.Context, []sourcecontract.Descriptor)
	// BindSource resolves one effective source input after admission. C4 assigns
	// Template, Artifact and Path; the hook supplies the exact source evidence.
	BindSource       func(context.Context, sourcecontract.Descriptor) (sourcecontract.Binding, error)
	TransformNative  func(context.Context, *wfv1.Workflow, TransformInput) error
	VerifyIdentities func(context.Context, IdentityRequest) (IdentityEvidence, error)
}

type TransformInput struct {
	// TransformNative may set HoldArmed on existing entries after installing the wrapper.
	// All other plan facts remain owned by admission.
	Plan           Plan
	Mode           Mode
	Identity       IdentityEvidence
	ScheduledChild bool
	// IssuedParameters contains exact tokens and literal values from the issuer,
	// never from authored workflow arguments. It is only an inventory resource.
	IssuedParameters map[string]string
	// InputLocations carries every effective input location from the admitted
	// call graph. A nil location denotes an unresolved runtime origin.
	InputLocations map[string]map[string][]*wfv1.ArtifactLocation
	// CredentialSteps carries the account key of templates receiving credentials, including unused ones.
	CredentialSteps map[string]string
	// DefaultBranchSteps selects the separate principal for delivered conditioned grants.
	DefaultBranchSteps map[string]bool
	// SecretGrants holds each template's deliverable grants for declared paths.
	SecretGrants   map[string][]GrantEvidence
	SourceBindings []sourcecontract.Binding
	Defaults       runtimeconfig.WorkflowDefaultsSnapshot
}

type IdentityRequest struct {
	Mode            Mode   `json:"mode"`
	Namespace       string `json:"namespace"`
	PipelineAccount string `json:"pipeline_account"`
	ResourceAccount string `json:"resource_account"`
}

type TemplateSnapshot struct {
	Namespace       string          `json:"namespace"`
	Name            string          `json:"name"`
	UID             string          `json:"uid"`
	ResourceVersion string          `json:"resource_version"`
	Spec            json.RawMessage `json:"spec"`
}

type AccountEvidence struct {
	Name string `json:"name"`
	UID  string `json:"uid"`
}

type IdentityEvidence struct {
	Namespace string           `json:"namespace"`
	Pipeline  AccountEvidence  `json:"pipeline"`
	Resource  *AccountEvidence `json:"resource,omitempty"`
	State     EvidenceState    `json:"state"` // verified|created_by_run|live_required|unknown
}

// InspectionReady reports whether an inspection knows every account the run
// will use: each one exists, or only the pipeline account is still to be created.
func (e IdentityEvidence) InspectionReady() bool {
	return e.State == StateVerified || e.State == StateCreatedByRun
}

type GrantEvidence struct {
	DefaultBranchOnly bool          `json:"default_branch_only,omitempty"`
	WithheldReason    string        `json:"withheld_reason,omitempty"`
	Repository        string        `json:"repo"`
	File              string        `json:"file"`
	Step              string        `json:"step"`
	Kind              string        `json:"kind"`
	Path              string        `json:"path"`
	Audience          string        `json:"audience"`
	Revision          string        `json:"revision"`
	State             EvidenceState `json:"state"` // verified|live_required|unknown
}

type Finding struct {
	// Advisory describes an authored choice without refusing admission.
	Advisory bool `json:"advisory,omitempty"`
	// Installation marks evidence supplied by the installation, not a YAML fault.
	Installation bool   `json:"installation,omitempty"`
	Path         string `json:"path"`
	Code         string `json:"code"`
	Reason       string `json:"reason"`
	Remedy       string `json:"remedy"`
	// Command is the admission-produced fix, separate from the bounded remedy.
	Command string `json:"command,omitempty"`
}

// Key returns the shared identity/grant tuple while evidence keeps its flat wire fields.
func (g GrantEvidence) Key() identityname.Key {
	return identityname.Key{Repository: g.Repository, File: g.File, Step: g.Step}
}
