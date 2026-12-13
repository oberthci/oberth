package installer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/mod/semver"
)

// Rollback verifies the earlier release before applying its complete chart.
func (m Maintenance) Rollback(ctx context.Context) error {
	if m.Engine == nil || !m.Engine.configured() {
		return rollbackStopped("configure rollback", "installation", false, problem("wiring", nil))
	}
	ctx, cancel := context.WithTimeout(ctx, m.Engine.chartLimit()+m.Engine.waitLimit()+2*time.Minute)
	defer cancel()
	unlock, err := m.Engine.Credentials.lock()
	if err != nil {
		return rollbackStopped("lock credentials", m.Engine.Credentials.path, false, err)
	}
	defer unlock()
	return m.rollback(ctx)
}
func (m Maintenance) rollback(ctx context.Context) (err error) {
	progress := &rollbackProgress{step: "read rollback record", object: m.Engine.Credentials.pathFor("rollback.json")}
	ctx = context.WithValue(ctx, rollbackProgressKey{}, progress)
	defer func() {
		if err != nil {
			err = rollbackStopped(progress.step, progress.object, progress.changing, err)
		}
	}()
	r, err := m.readRecord()
	if err != nil {
		return err
	}
	if r.Options.Schema != r.TargetSchema {
		return m.schemaRecovery("rollback-schema", nil, r)
	}
	rollbackStep(ctx, "verify cluster", "cluster "+r.Context, false)
	uid, err := m.Engine.Cluster.UID(ctx)
	if err != nil {
		return problem("cluster", err)
	}
	if r.Context != m.Engine.Cluster.Context || r.ClusterUID != uid {
		return described("target", nil, "The rollback record belongs to a different cluster or context.")
	}
	rollbackStep(ctx, "read release history", "Helm release "+r.Namespace+"/oberth", false)
	history, err := m.Engine.Charts.Read(ctx, r.Namespace)
	if err != nil {
		return err
	}
	if r.superseded(history) {
		return problem("rollback-superseded", nil)
	}
	if err = r.checkForeign(history); err != nil {
		return err
	}
	if r.State == "done" {
		return nil
	}
	rollbackStep(ctx, "check live holds", "Workflow "+rollbackPipeline(r)+"/*", false)
	if _, err := m.upgradeRuns(ctx, rollbackPipeline(r)); err != nil {
		return err
	}
	return m.rollbackSource(ctx, r, history)
}

func (m Maintenance) rollbackSource(ctx context.Context, r Record, history History) error {
	if sourceUnchanged(r, history.Latest) && !m.Engine.administratorRollout(r) {
		return m.finishRollback(ctx, r, nil, false)
	}
	if !sourceUnchanged(r, history.Latest) && !rollbackLineage(r, history.Latest) {
		return changedRevision(history.Latest.Number, nil)
	}
	rollbackStep(ctx, "check downgrade grants", "Helm release "+r.Namespace+"/oberth", false)
	if err := m.checkGrantDowngrade(ctx, r.Source.Version, history.baseline().Version); err != nil {
		return err
	}
	return m.applyRollback(ctx, r)
}
func (m Maintenance) applyRollback(ctx context.Context, r Record) error {
	rollbackStep(ctx, "prepare earlier release", "Helm release "+r.Namespace+"/oberth", false)
	plan, err := m.rollbackPlan(ctx, r)
	if err != nil {
		return err
	}
	defer plan.Close()
	pipeline := settingText(plan.request.Values, "pipeline", "namespace")
	if pipeline == "" {
		pipeline = pipelineNamespace(r.Namespace)
	}
	rollbackStep(ctx, "check live holds", "Workflow "+pipeline+"/*", false)
	if _, err = m.upgradeRuns(ctx, pipeline); err != nil {
		return err
	}
	if plan.previous.BootstrapPending {
		rollbackStep(ctx, "complete administrator", "Secret "+r.Namespace+"/oberth-admin", true)
		if _, err = m.Engine.completeAdministrator(ctx, plan.previous, plan.admin); err != nil {
			return err
		}
	}
	rollbackStep(ctx, "release archive finalizers", "Workflow "+pipeline+"/*", true)
	if err = m.Engine.releaseRunFinalizers(ctx, FinalizerScope{Namespace: pipeline, Instance: r.Namespace}); err != nil {
		return err
	}
	rolled := m.Engine.watchController(ctx, r.Namespace)
	rollbackStep(ctx, "apply earlier chart", "Helm release "+r.Namespace+"/oberth", true)
	if err = m.revertChart(ctx, r, plan); err != nil {
		return err
	}
	return m.finishRollback(ctx, r, plan, rolled())
}
func (m Maintenance) rollbackPlan(ctx context.Context, r Record) (*Plan, error) {
	if m.ReleaseFiles == nil {
		return nil, problem("wiring", nil)
	}
	files, err := m.ReleaseFiles(ctx, r.Source.Version)
	if err != nil {
		return nil, problem("release", err)
	}
	earlier, err := LoadRelease(ctx, files, r.Source.Version)
	if err != nil {
		return nil, rollbackReleaseProblem(err, r.Source.Version)
	}
	if earlier.schema() != r.Options.Schema || earlier.protocol().SchemaIdentity != r.Options.Protocol.SchemaIdentity || earlier.protocol().AuditDomain != r.Options.Protocol.AuditDomain {
		return nil, problem("restore-proof", nil)
	}
	c := deployedChoices(Choices{Context: r.Context, Namespace: r.Namespace, Values: operatorValues(r.Source.Values)}, r.Source.Values)
	// The recorded configuration replaces the current release's choices;
	// merging would retain fields introduced by the release being rolled back.
	c.replaceValues = true
	c.keepAdministrator = true
	c.statusOrigins = inheritedStatusOrigins(r.Source.Values)
	// The source pins come from the recorded source revision, not from the
	// revision being rolled back.
	c.ClearSourcePins = true
	if c.SourcePins, err = savedSourcePins(r.Source.Values); err != nil {
		return nil, described("source-pins", err, "Saved policy: "+err.Error())
	}
	p, err := m.Engine.prepare(ctx, earlier, c, earlier.schema())
	// A chosen HTTPS Service port is carried only to an earlier chart that
	// declares it; otherwise the earlier release would move it silently.
	var fixed *Problem
	if errors.As(err, &fixed) && fixed.Code == "service-port-chart" {
		return nil, described("rollback-service-port", nil, fixed.Detail+"; earlier release: "+r.Source.Version)
	}
	if err != nil {
		return nil, err
	}
	p.request.Recovery = nil
	p.request.RollbackID = r.ID()
	if err = m.validateRollback(ctx, r, p); err != nil {
		p.Close()
		return nil, err
	}
	return p, nil
}
func (m Maintenance) validateRollback(ctx context.Context, r Record, p *Plan) error {
	if !sourceUnchanged(r, p.history.Latest) && !rollbackLineage(r, p.history.Latest) {
		return changedRevision(p.history.Latest.Number, nil)
	}
	if _, err := m.Engine.revalidate(ctx, p); err != nil {
		return err
	}
	return m.checkGrantDowngrade(ctx, r.Source.Version, p.history.baseline().Version)
}
func (m Maintenance) revertChart(ctx context.Context, r Record, plan *Plan) error {
	latest := plan.history.Latest
	if latest.RollbackID == r.ID() && latest.Version == r.Source.Version && latest.Status == "deployed" {
		return nil
	}
	request := plan.request
	chart, cancel := context.WithTimeout(ctx, m.Engine.chartLimit())
	defer cancel()
	return m.Engine.Charts.Apply(chart, request)
}

// finishRollback waits for the restored server and, when the rollback changed
// the controller, for the restored controller, within one readiness deadline.
func (m Maintenance) finishRollback(ctx context.Context, r Record, plan *Plan, rolled bool) error {
	rollbackStep(ctx, "read current profile", m.Engine.Credentials.path, false)
	profile, err := m.Engine.Credentials.profile()
	if err != nil {
		return err
	}
	if plan != nil {
		var host []byte
		profile, host = m.Engine.Credentials.profileEndpoint(profile, plan.choices, plan.identities.Host.Data["public"])
		if err = m.Engine.Credentials.save(filepath.Base(profile.KnownHosts), host); err != nil {
			return err
		}
	}
	profile.ServerVersion = r.Source.Version
	waiting, cancel := context.WithTimeout(ctx, m.Engine.waitLimit())
	defer cancel()
	rollbackStep(ctx, "verify earlier server", "Deployment "+r.Namespace+"/oberth", false)
	if err = m.Engine.waitReady(waiting, profile, "", nil); err != nil {
		return described("upgrade-failed", err, "Retry: oberth rollback")
	}
	raw, _ := json.Marshal(r)
	profile, err = m.Engine.activateProfile(profile, publicDigest(raw))
	if err != nil {
		return err
	}
	// Retain earlier files until the rest of rollback has completed.
	helper, repointed := m.Engine.repointGit(ctx, profile)
	if rolled {
		rollbackStep(ctx, "verify earlier controller", "Deployment "+r.Namespace+"/workflow-controller", false)
		err = m.Engine.waitController(waiting, r.Namespace)
	}
	if err != nil {
		return described("upgrade-failed", err, "Retry: oberth rollback")
	}
	pipeline := profile.PipelineNamespace
	if pipeline == "" {
		pipeline = pipelineNamespace(r.Namespace)
	}
	rollbackStep(ctx, "finish archive finalizers", "Workflow "+pipeline+"/*", true)
	if err = m.Engine.releaseRunFinalizers(ctx, FinalizerScope{Namespace: pipeline, Instance: r.Namespace}); err != nil {
		return err
	}
	rollbackStep(ctx, "save restored profile", m.Engine.Credentials.path, true)
	if err = m.Engine.Credentials.saveProfile(profile, publicDigest(raw)); err != nil {
		return err
	}
	if err = m.Engine.retireProfileCredentials(profile, helper, repointed); err != nil {
		return err
	}
	r.State = "done"
	rollbackStep(ctx, "save rollback completion", m.Engine.Credentials.pathFor("rollback.json"), true)
	return m.saveRecord(r)
}

// RollbackFinished reports whether the saved record is already rolled back;
// a missing or unreadable record is left to Rollback to report.
func (m Maintenance) RollbackFinished() bool {
	r, err := m.readRecord()
	return err == nil && r.State == "done"
}

// RolledBack names the release and revision a completed rollback left deployed.
func (m Maintenance) RolledBack(ctx context.Context) (UpgradeCompletion, error) {
	r, err := m.readRecord()
	if err != nil {
		return UpgradeCompletion{}, rollbackStopped("read completed rollback record", m.Engine.Credentials.pathFor("rollback.json"), true, err)
	}
	h, err := m.Engine.Charts.Read(ctx, r.Namespace)
	if err != nil {
		return UpgradeCompletion{}, rollbackStopped("read completed release history", "Helm release "+r.Namespace+"/oberth", true, err)
	}
	return UpgradeCompletion{From: r.TargetVersion, To: h.Latest.Version, Revision: h.Latest.Number}, nil
}

func rollbackLineage(r Record, latest Revision) bool {
	if latest.Number == r.TargetRevision && latest.Version == r.TargetVersion {
		return latest.Installer()
	}
	return latest.Number >= r.TargetRevision && latest.Version == r.Source.Version && latest.Installer() && latest.RollbackID == r.ID()
}

func sourceUnchanged(r Record, latest Revision) bool {
	return latest.Number == r.Source.Number && latest.Version == r.Source.Version && latest.Status == "deployed" && latest.Kind == r.Source.Kind
}

func (r Record) superseded(h History) bool {
	return h.Choices.Number > r.TargetRevision && !rollbackLineage(r, h.Latest)
}
func (r Record) checkForeign(h History) error {
	for _, number := range h.Foreign {
		if number > r.TargetRevision {
			return described("foreign-rollback", nil, fmt.Sprintf("Latest revision %d: %s (%s).", h.Latest.Number, h.Latest.Version, h.Latest.Status))
		}
	}
	return nil
}

func rollbackReleaseProblem(err error, version string) error {
	var refusal *Problem
	if !errors.As(err, &refusal) {
		return described("release", err, "Required rollback version: "+version)
	}
	public := *refusal
	public.Detail = strings.TrimSpace(public.Detail + "\nRequired rollback version: " + version)
	return &public
}

// RollbackReview shows the saved transition without contacting or changing the installation.
func (m Maintenance) RollbackReview() ([]string, error) {
	r, err := m.readRecord()
	if err != nil {
		return nil, err
	}
	lines := []string{
		fmt.Sprintf("Rollback: %s -> %s", r.TargetVersion, r.Source.Version),
		"Rollback record: " + m.Engine.Credentials.pathFor("rollback.json"),
		"Rollback keeps the current administrator key; copied old credentials stay revoked.",
		"Use the verified upgrade CLI with the current profile; preserve oberth-admin.",
		fmt.Sprintf("Source: %s; revision %d; schema %d", r.Source.Version, r.Source.Number, r.Options.Schema),
		fmt.Sprintf("Target: %s; revision %d; schema %d", r.TargetVersion, r.TargetRevision, r.TargetSchema),
		"State: " + r.State,
		"Backup: " + r.BackupPath,
		r.backupScopeReview(),
	}
	if recovery := schemaRecoveryReview(r); len(recovery) > 0 {
		return append(lines, recovery...), nil
	}
	if r.State != "done" {
		lines = append(lines, strings.Split(maintenanceNotice, "\n")...)
	}
	lines = append(lines,
		"If interrupted, rerun oberth rollback --release-dir <verified-source-dir> --yes with the same profile.",
		"Before downgrading, cancel non-terminal resumed runs or wait for them to finish.",
		"An orphaned resumed Workflow needs its "+archiveFinalizer+" finalizer removed by hand.",
	)
	if semver.Compare(r.TargetVersion, "v0.30.19") >= 0 && semver.Compare(r.Source.Version, "v0.30.19") < 0 {
		lines = append(lines,
			"Sealed schedule admissions from v0.30.19 may refuse after this downgrade.",
			"Pause schedules; finish or cancel every child and verify collection, then remove CronWorkflows before downgrading.",
			"Recreate schedules with the restored release before resuming them.",
			"Backups taken by v0.30.19 need v0.30.19+ to verify their signed manifests.",
			"Keep a verified v0.30.19+ recovery CLI and the pre-upgrade backup.",
		)
	}
	return lines, nil
}
