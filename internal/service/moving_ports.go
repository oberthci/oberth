package service

import (
	"context"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
)

// PublicationStore commits attempts, delivery, release receipts and observations together.
type PublicationStore interface {
	PublishedRelease(context.Context, string, string) (model.Publication, error)
	Publication(context.Context, string) (model.Publication, error)
	Publications(context.Context, stateport.RecordFilter) ([]model.Publication, error)
	PendingPublications(context.Context, stateport.RecordFilter) ([]model.Publication, error)
	PreparePublication(context.Context, stateport.Action, stateport.PublicationIntent) error
	BindPublication(context.Context, stateport.Action, string, string) (model.Publication, error)
	StartPublicationAttempt(context.Context, stateport.Action, stateport.PublicationAttempt) (model.Publication, error)
	SettlePublication(context.Context, stateport.Action, stateport.PublicationResult) error
	RetryPublication(context.Context, stateport.Action, stateport.PublicationAttempt) error
	AbandonPublication(context.Context, stateport.Action, string) error
}

type PromotionStore interface {
	PreparePromotion(context.Context, stateport.Action, model.Promotion) error
	Promotion(context.Context, string) (model.Promotion, error)
	PromotionForRun(context.Context, string) (model.Promotion, error)
	Promotions(context.Context, stateport.RecordFilter) ([]model.Promotion, error)
	FinishPromotion(context.Context, stateport.Action, stateport.PromotionUpdate) error
}

// MovingGit owns single-source preparation and exact fenced publication/read-back.
type MovingGit interface {
	SourceChanges(context.Context, gitport.Revision, string, int) (map[string]bool, error)
	RemoteRef(context.Context, string, string) (gitport.Ref, error)
	PreparePromotion(context.Context, gitport.PromotionRequest) (gitport.Promotion, error)
	Publish(context.Context, model.Publication) (gitport.PublicationReceipt, error)
}

type HoldStore interface {
	RecordHoldLoss(context.Context, model.LiveHold) error
	UnclaimedHolds(context.Context, string, string, []model.HeldNotice) ([]int, error)
	HoldParticipants(context.Context, stateport.HoldAction) ([]model.HoldParticipant, error)
	TellHold(context.Context, stateport.Action, stateport.HoldAction) error
	HoldRelease(context.Context, stateport.HoldAction) (string, error)
	HoldReleased(context.Context, string, *string, string) (bool, error)
	AssistStats(context.Context, stateport.AssistStatsFilter) (model.AssistStats, error)
	RefuseHold(context.Context, stateport.Action, stateport.HoldRefusal) error
	HoldRecord(context.Context, stateport.HoldAction) (model.HoldRecord, error)
	HoldCounts(context.Context, string) (*model.HoldCounts, error)
	AssistHistory(context.Context, string, int64, int) (model.AssistHistory, error)
	AssistPatchHead(context.Context, string) (model.AssistCycle, error)
	AssistCycle(context.Context, stateport.HoldAction) (model.AssistCycle, error)
	OpenAssistCycle(context.Context, string, string) (model.AssistCycle, error)
	Assist(context.Context, stateport.Action, stateport.HoldAction) error
}

type HoldResumption struct {
	CommitSource   []sourcecontract.Binding
	CommitDispatch func(context.Context, stateport.AssistCycleChange) error
	ExportNote     func(string)
	FromStep       string
	Patch          string
	BeforeResume   func(context.Context) (string, error)
	BeforeDispatch func(context.Context) error
	// SecretPush refuses unless the caller may push to the run's ref; the
	// executor asks it only when a secret step would run after the repair.
	SecretPush func(context.Context) error
}

type HoldInspection struct {
	Args       apicontract.RunHoldExecArgs
	BeforeExec func(context.Context) error
	SecretPush func(context.Context) error
}

// HoldExec is implemented by native execution and logs; service owns authority/audit.
type HoldExec interface {
	Pickup(context.Context, stateport.Run, model.LiveHold, *int64) (time.Time, error)
	Patch(context.Context, stateport.Run, apicontract.RunPatchArgs) (apicontract.RunPatch, error)
	Resume(context.Context, stateport.Run, model.LiveHold, HoldResumption) error
	List(context.Context, stateport.Run) ([]model.LiveHold, error)
	Abandon(context.Context, stateport.Run, model.LiveHold) error
	// GoOn releases the held step and lets its run continue without a fix.
	GoOn(context.Context, stateport.Run, model.LiveHold) error
	Exec(context.Context, stateport.Run, model.LiveHold, HoldInspection) (apicontract.ExecResult, error)
}

type Timer interface{ Stop() bool }
type AfterFunc func(time.Duration, func()) Timer
