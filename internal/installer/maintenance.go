package installer

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
	"io/fs"
)

type Maintenance struct {
	probeDelays     *[3]time.Duration // tests only; nil keeps the 30-second rule
	Engine          *Engine
	ReleaseFiles    func(context.Context, string) (fs.FS, error)
	LiveState       func(context.Context) (stateport.Options, error)
	Source          SnapshotPort
	ActiveRuns      func(context.Context, string) (int, error)
	LiveHolds       func(context.Context) (HoldSummary, error)
	AuthorityGrants func(context.Context) ([]stateport.GrantChange, error)
	Options         stateport.Options

	ForceDowngradeWithoutGrantCheck bool
	DowngradeWarning                func(string) error
}
type UpgradeOptions struct {
	NoBackup    bool
	WithHistory bool
	// MaxDatabaseBytes overrides this pre-backup; nil keeps the port's options,
	// while zero delegates the producer bound to the server configuration.
	MaxDatabaseBytes *int64
}
type UpgradePlan struct {
	repair   *Record
	complete *Record
	Plan     *Plan
	record   Record
	options  UpgradeOptions
}

// Record is the local durable recovery authority for one reviewed transition.
type Record struct {
	AdminKey       string            `json:"admin_key"`
	Operation      string            `json:"operation"`
	Context        string            `json:"context"`
	ClusterUID     string            `json:"cluster_uid"`
	Namespace      string            `json:"namespace"`
	Source         Revision          `json:"source"`
	TargetVersion  string            `json:"target_version"`
	TargetRevision int               `json:"target_revision"`
	TargetSchema   int               `json:"target_schema"`
	Options        stateport.Options `json:"options"`
	BackupPath     string            `json:"backup_path,omitempty"`
	Archive        *Archive          `json:"archive,omitempty"`
	State          string            `json:"state"`
}

func (m Maintenance) PlanUpgrade(ctx context.Context, r Release, c Choices, o UpgradeOptions) (*UpgradePlan, error) {
	p, repair, activity, err := m.prepareUpgrade(ctx, r, c, o)
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*UpgradePlan, error) { p.Close(); return nil, err }
	complete, repair, err := m.upgradeRoute(ctx, p, r, repair)
	if err != nil {
		return fail(err)
	}
	if complete != nil {
		complete.Plan.review = append(complete.Plan.review, upgradeRunsReviewLines(activity)...)
		complete.Plan.review = append(complete.Plan.review, m.Engine.reviewBackup(ctx, complete.Plan)...)
		complete.Plan.rehash()
		return complete, nil
	}

	record := Record{AdminKey: p.previous.AdminKey, State: "pending", Operation: p.Digest(), Context: c.Context, ClusterUID: p.uid, Namespace: p.choices.Namespace, Source: p.history.baseline(),
		TargetVersion: r.Version(), TargetRevision: p.history.Latest.Number + 1, TargetSchema: r.schema(), Options: m.Options}
	record.Source.Values = p.history.Choices.Values
	if repair != nil {
		if !rollbackLineage(*repair, p.history.Latest) {
			return fail(changedRevision(p.history.Latest.Number, nil))
		}
		record.Options = repair.Options
		record.Source = repair.Source
		record.AdminKey = repair.AdminKey
	}
	record.Options = o.backupOptions(record.Options)
	if !o.NoBackup {
		record.BackupPath = m.upgradeBackupPath(record)
	}
	p.review = review(p, record.Source.Version+" -> "+r.Version())
	if record.Options.Schema != record.TargetSchema {
		p.review = append(p.review, fmt.Sprintf("Schema: %d -> %d (no rollback below %d; take a volume copy first)", record.Options.Schema, record.TargetSchema, record.TargetSchema))
	}
	if settingText(p.request.Values, "secretStore", "bundled") == "on" {
		p.review = append(p.review, "If the store restarts sealed, run oberth unseal, then repeat oberth upgrade.")
	}
	if err = m.Engine.reviewPendingStore(p); err != nil {
		return fail(err)
	}
	p.review = append(p.review, strings.Split(maintenanceNotice, "\n")...)
	p.review = append(p.review, upgradeOutageReview(activity)...)
	p.review = append(p.review,
		"Log backfill: one-time storage up to 64 MiB per finished run.",
		"Uninstall releases archive finalizers first; preserve needed logs before uninstall.",
		fmt.Sprintf("Backup: %t; rollback record is saved before changes.", !o.NoBackup),
		"Automatic upgrade backups are database-only; take a full backup separately.")
	p.review = append(p.review, record.backupScopeReview())
	if record.BackupPath != "" {
		// The file is named when the apply starts it; the review can only name its directory.
		p.review = append(p.review, "Pre-upgrade backup will be written to "+m.Engine.Credentials.path+"/")
	}
	if repair != nil {
		p.review = append(p.review, "Repair: roll back the interrupted change, then apply this release.")
	}
	p.review = append(p.review, schemaRecoveryReview(record)...)
	p.review = append(p.review, m.Engine.reviewBackup(ctx, p)...)
	p.rehash()
	return &UpgradePlan{Plan: p, record: record, options: o, repair: repair}, nil
}
func (r Record) ID() string {
	raw, _ := json.Marshal(struct {
		UID, Namespace     string
		Version, Operation string
		From, To           int
	}{r.ClusterUID, r.Namespace, r.TargetVersion, r.Operation, r.Source.Number, r.TargetRevision})
	return publicDigest(raw)[:24]
}
func (m Maintenance) Upgrade(ctx context.Context, p *UpgradePlan, approved string, progress Progress) (result Result, err error) {
	if err = m.validateApproval(p, approved); err != nil {
		return result, err
	}
	ctx, cancel := context.WithTimeout(ctx, m.Engine.chartLimit()+m.Engine.waitLimit()+2*time.Minute)
	defer cancel()
	activity, err := m.liveActivity(ctx, p.Plan.choices.PipelineNamespace)
	if err != nil {
		return result, err
	}
	unlock, e := m.Engine.Credentials.lock()
	if e != nil {
		return result, e
	}
	defer unlock()
	if p.complete != nil && p.complete.TargetVersion == p.record.TargetVersion {
		result, err = m.completeUpgrade(ctx, p)
		result.CarriedHolds = activity.holds.Count
		return result, err
	}
	record, err := m.beginUpgrade(ctx, p)
	if err != nil {
		return result, err
	}
	result, err = m.Engine.apply(ctx, p.Plan, approved, progress)
	if err != nil {
		if record.Options.Schema != record.TargetSchema {
			return result, m.schemaRecovery("upgrade-schema-failed", err, record)
		}
		return result, described("upgrade-failed", err, record.backupScopeReview()+"\nRollback record: "+m.Engine.Credentials.pathFor("rollback.json")+"\n"+upgradeCause(err))
	}
	record.State = "completed"
	if err = m.saveRecord(record); err != nil {
		return result, err
	}
	result.CarriedHolds = activity.holds.Count
	result.Upgrade = UpgradeCompletion{From: record.Source.Version, To: record.TargetVersion, Revision: record.TargetRevision}
	m.finishUpgradeBackups(&result, record)
	return result, nil
}
func (m Maintenance) validateApproval(p *UpgradePlan, approved string) error {
	if p == nil || p.Plan == nil || approved == "" || approved != p.Plan.Digest() {
		return problem("review", nil)
	}
	if m.Engine == nil || !m.Engine.configured() {
		return problem("wiring", nil)
	}
	return nil
}

// discardUnrecorded removes the completed owner-named archive not yet in its record.
func (m Maintenance) discardUnrecorded(path string) error {
	f, err := m.Engine.Credentials.root.OpenFile(strings.TrimPrefix(path, m.Engine.Credentials.path+"/"), 0, 0)
	if isAbsent(err) {
		return nil
	}
	if err != nil {
		return problem("custody", err)
	}
	st, err := f.Stat()
	_ = f.Close()
	if err != nil || !private(st, false) {
		return problem("custody", err)
	}
	return m.Engine.Credentials.root.Remove(st.Name())
}
func (m Maintenance) saveRecord(r Record) error {
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	c := m.Engine.Credentials
	name := "record-" + publicDigest(raw) + ".json"
	if err = c.save(name, raw); err != nil {
		return err
	}
	if err = c.root.Rename(name, "rollback.json"); err != nil {
		return problem("custody", err)
	}
	return c.directory.Sync()
}

func (m Maintenance) readRecord() (Record, error) {
	raw, err := m.Engine.Credentials.read("rollback.json")
	if isAbsent(err) {
		return Record{}, problem("rollback-missing", err)
	}
	if err != nil {
		return Record{}, described("rollback", err, m.Engine.Credentials.pathFor("rollback.json"))
	}
	var r Record
	if json.Unmarshal(raw, &r) != nil {
		return Record{}, problem("rollback", nil)
	}
	return r, nil
}
func (m Maintenance) interrupted(ctx context.Context, namespace, target string) (*Record, error) {
	r, err := m.readRecord()
	if isAbsent(err) {
		return nil, nil
	}
	if err != nil || r.finishedFor(target) {
		return nil, err
	}
	namespace, err = m.Engine.installationNamespace(namespace)
	if err != nil {
		return nil, err
	}
	if r.Namespace != namespace {
		return nil, described("target", nil, "The upgrade record belongs to a different installation namespace.")
	}
	h, err := m.Engine.Charts.Read(ctx, namespace)
	if err != nil {
		return nil, err
	}
	if r.superseded(h) || sourceUnchanged(r, h.Latest) || r.checkForeign(h) != nil {
		return nil, nil
	}
	if !rollbackLineage(r, h.Latest) {
		return nil, changedRevision(h.Latest.Number, nil)
	}
	// Retrying the recorded target keeps its earlier rollback source, even
	// when a rollback stopped before changing the deployed server.
	if r.State == "completed" {
		r.State = "pending"
	}
	return &r, nil
}

func (r Record) finishedFor(target string) bool {
	return r.State == "done" || r.State == "completed" && r.TargetVersion != target
}
func (m Maintenance) repairUpgrade(ctx context.Context, p *UpgradePlan) (Record, error) {
	// Upgrade already counted the holds; its repair carries them through the
	// earlier chart too. An explicit Rollback retains its live-hold refusal.
	m.LiveHolds = nil
	if err := m.rollback(ctx); err != nil {
		return Record{}, err
	}
	h, err := m.Engine.Charts.Read(ctx, p.record.Namespace)
	if err != nil {
		return Record{}, err
	}
	if h.Latest.Version != p.repair.Source.Version || h.Latest.Status != "deployed" || !rollbackLineage(*p.repair, h.Latest) {
		return Record{}, changedRevision(h.Latest.Number, nil)
	}
	p.Plan.history = h
	p.Plan.request.bindHistory(h)
	p.Plan.request.Recovery = nil
	// This approved rollback activated the same staged key. Keep every other
	// reviewed identity field for the revalidation before target application.
	p.Plan.previous = p.Plan.previous.activatedAdministrator()
	r := p.record
	r.Source = h.Deployed
	r.Source.Values = h.Choices.Values
	r.TargetRevision = h.Latest.Number + 1
	if !p.options.NoBackup {
		r.BackupPath = m.upgradeBackupPath(r)
	}
	return r, nil
}

func (m *Maintenance) prepareUpgrade(ctx context.Context, r Release, c Choices, o UpgradeOptions) (*Plan, *Record, maintenanceActivity, error) {
	repair, err := m.selectUpgradeState(ctx, r, c)
	if err != nil {
		return nil, nil, maintenanceActivity{}, err
	}
	if err = m.validateUpgrade(r, o); err != nil {
		return nil, nil, maintenanceActivity{}, err
	}
	p, err := m.Engine.prepare(ctx, r, c, m.Options.Schema)
	if err != nil {
		return nil, nil, maintenanceActivity{}, err
	}
	fail := func(err error) (*Plan, *Record, maintenanceActivity, error) {
		p.Close()
		return nil, nil, maintenanceActivity{}, err
	}
	if p.history.Deployed.Number == 0 && p.history.Latest.Status != "superseded" {
		return fail(problem("upgrade-source", nil))
	}
	if err = checkUpgradeSource(p, repair); err != nil {
		return fail(err)
	}
	if err = m.checkGrantDowngrade(ctx, r.Version(), p.history.baseline().Version); err != nil {
		return fail(err)
	}
	activity, err := m.liveActivity(ctx, p.choices.PipelineNamespace)
	if err != nil {
		return fail(err)
	}

	return p, repair, activity, nil
}

func (m Maintenance) beginUpgrade(ctx context.Context, p *UpgradePlan) (record Record, err error) {
	if _, err = m.Engine.revalidate(ctx, p.Plan); err != nil {
		return Record{}, err
	}
	record = p.record
	if err = m.checkGrantDowngrade(ctx, record.TargetVersion, p.Plan.history.baseline().Version); err != nil {
		return Record{}, err
	}
	if p.repair != nil {
		if record, err = m.repairUpgrade(ctx, p); err != nil {
			return Record{}, err
		}
		if _, err = m.Engine.revalidate(ctx, p.Plan); err != nil {
			return Record{}, err
		}
	}
	if err = m.saveRecord(record); err != nil {
		return Record{}, err
	}
	if !p.options.NoBackup {
		if err = m.discardUnrecorded(record.BackupPath); err != nil {
			return Record{}, err
		}
		archive, e := Backup(ctx, BackupConfig{Source: m.Source, Options: record.Options, Recipient: p.Plan.previous.BackupRecipient, Path: record.BackupPath})
		if e != nil {
			return Record{}, e
		}
		archive.StoreSnapshotHint = ""
		record.Archive = &archive
		if err = m.saveRecord(record); err != nil {
			return Record{}, err
		}
	}
	return record, nil
}

func (m Maintenance) validateUpgrade(r Release, o UpgradeOptions) error {
	if err := o.validateBackupLimit(); err != nil {
		return err
	}
	if m.Engine == nil || !m.Engine.configured() {
		return problem("wiring", nil)
	}
	if !o.NoBackup && m.Source == nil {
		return problem("wiring", nil)
	}
	if !r.Verified() {
		return problem("release", nil)
	}
	if err := m.Options.Validate(); err != nil {
		return err
	}
	if m.Options.Protocol.SchemaIdentity != r.protocol().SchemaIdentity || m.Options.Protocol.AuditDomain != r.protocol().AuditDomain {
		return problem("restore-proof", nil)
	}

	return nil
}

// Reuse the native run count; a terminal installation cannot have live holds.
func (m Maintenance) liveActivity(ctx context.Context, namespace string) (maintenanceActivity, error) {
	active := m.ActiveRuns
	if active == nil {
		active = m.Engine.activeRuns
	}
	count, err := active(ctx, namespace)
	activity := maintenanceActivity{runs: count}
	if err != nil || count == 0 || m.LiveHolds == nil {
		return activity, err
	}
	activity.holds, err = m.LiveHolds(ctx)
	return activity, err
}

func (m Maintenance) checkRollbackHolds(ctx context.Context, namespace string) error {
	activity, err := m.liveActivity(ctx, namespace)
	if err != nil {
		return err
	}
	if activity.holds.Count > 0 {
		return activity.holds.refusal()
	}
	return nil
}
