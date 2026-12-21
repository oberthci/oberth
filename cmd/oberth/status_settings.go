package main

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/runtimeconfig"
	"github.com/oberthci/oberth/internal/sourcedelivery"
	"github.com/oberthci/oberth/internal/stateport"
)

// installationSettings contains only public scalar chart facts. Never add raw
// values, runtime defaults, environment, credentials or mounted file contents.
type installationSettings struct {
	PodDefaults     bool              `json:"pod_defaults"`
	LinkLocalFilter bool              `json:"link_local_filter"`
	PodSecurity     string            `json:"pod_security"`
	BundledStore    bool              `json:"bundled_store"`
	HTTPSNodePort   int               `json:"https_node_port"`
	SSHNodePort     int               `json:"ssh_node_port"`
	SourceImage     string            `json:"source_image"`
	ControllerImage string            `json:"controller_image"`
	ExecutorImage   string            `json:"executor_image"`
	StoreImage      string            `json:"store_image"`
	DataSize        string            `json:"data_size"`
	TmpSize         string            `json:"tmp_size"`
	Origins         map[string]string `json:"origins"`
}

// effectiveSettings is an allowlist, not a serializer of serverConfig. In
// particular a future config field cannot silently become a status field.
func (a serverAdministration) effectiveSettings(ctx context.Context, parts []apicontract.PartStatus, observations []apicontract.EffectiveSetting) []apicontract.EffectiveSetting {
	rows := settingsRows{origins: a.owner.c.config.Installation.Origins}
	rows.server(a.owner.c.config, a.owner.settings)
	rows.values = append(rows.values, observations...)
	if a.owner.wiring == nil {
		rows.pins(a.owner.settings.SourcePolicy)
	} else if policy, err := a.owner.wiring.CurrentSourcePolicy(ctx, nil); err == nil {
		rows.observe(apicontract.SettingSourcePins, len(policy.Pairs()))
	} else {
		rows.observe(apicontract.SettingSourcePins, "unavailable")
	}
	rows.observations(ctx, a, parts)
	rows.installation(a.owner.c.config.Installation)
	return rows.values
}

type settingsRows struct {
	values  []apicontract.EffectiveSetting
	origins map[string]string
}

func (s *settingsRows) add(name string, value any) {
	source, known := s.origins[name]
	if !known {
		source = "default"
	}
	if source != "default" && source != "chosen" {
		source = ""
	}
	s.values = append(s.values, apicontract.EffectiveSetting{Name: name, Value: fmt.Sprint(value), Source: source})
}

// derived reports a value computed from another setting, with that setting's origin.
func (s *settingsRows) derived(name, from string, value any) {
	s.add(from, nil)
	row := &s.values[len(s.values)-1]
	row.Name, row.Value = name, fmt.Sprint(value)
}

func (s *settingsRows) observe(name string, value any) {
	s.values = append(s.values, apicontract.EffectiveSetting{Name: name, Value: fmt.Sprint(value)})
}

func (s *settingsRows) server(c serverConfig, r serverRuntime) {
	s.add("version", binaryVersion())
	s.add("commit", commit)
	s.add("build date", date)
	s.add("Git binary", r.GitBinary)
	s.add(apicontract.SettingDatabaseFile, c.DatabaseFile)
	limit, _ := (stateport.Options{MaxBytes: c.Backup.MaxDatabaseBytes}).Limit()
	s.add(apicontract.SettingBackupMaxBytes, limit)
	s.add(apicontract.SettingNamespace, c.Namespace)
	s.add(apicontract.SettingPipelineNamespace, c.PipelineNamespace)
	s.add("controller namespace", c.ArgoNamespace)
	s.add(apicontract.SettingServerURL, c.Public.URL)
	s.add(apicontract.SettingSSHPort, c.Public.SSHPort)
	s.add("HTTPS listen", c.Listen.HTTPS)
	s.add("SSH listen", c.Listen.SSH)
	s.add("source listen", c.Listen.Source)
	s.add("health listen", c.Listen.Health)
	s.add(apicontract.SettingLogBytes, c.Logs.RunLimitBytes)
	s.add("log retention budget bytes", c.Logs.RetentionBudgetBytes)
	s.add(apicontract.SettingScheduleEntries, c.Schedules.MaxEntries)
	s.add(apicontract.SettingAssistTTL, c.Assist.TTLSeconds)
	s.add(apicontract.SettingAssistDefault, c.Assist.DefaultOn)
	s.add(apicontract.SettingAssistDefaultTTL, c.Assist.DefaultTTLSeconds)
	s.add("source timeout seconds", r.SourceTimeoutSeconds)
	s.add("admission timeout seconds", r.AdmissionTimeoutSeconds)
	s.add("source client burst", r.SourceClientBurst)
	b, _ := sourcedelivery.ResolveSettings(r.SourceDelivery)
	capacity, _ := runtimeconfig.ResolveCapacity(r.SourceDelivery)
	retained, _ := runtimeconfig.ResolveObservationRetention(r.RetainedObservationsPerIdentity)
	s.add(apicontract.SettingRetainedTasks, retained)
	runs := capacity.ConcurrentRuns
	s.add("source delivery", fmt.Sprintf("concurrent_runs=%d exports=%d archives=%d transfers=%d auth=%d workflow_waiters=%d", runs, b.Exports, b.Archives, b.Transfers, b.Auth, b.WorkflowWaiters))
	s.derived("agent observation", "source delivery", fmt.Sprintf("agents=%d tasks/identity=%d retained=%d waits/shared=%d streams/shared=%d floor/identity=%d", runs, runtimeconfig.ObservationsPerIdentity, retained*runs, capacity.GlobalConnections(), capacity.GlobalConnections(), runtimeconfig.ConnectionFloorPerIdentity))
	s.add("receive input bytes", r.ReceiveMaxInputBytes)
	s.add("default branch", r.DefaultBranch)
	s.add("image prefixes", r.ImagePrefixes)
	s.add("workflow defaults digest", r.Defaults.Digest)
	s.add("server image", r.HelperImage)
}

func (s *settingsRows) pins(policy json.RawMessage) {
	var pins map[string][]string
	if json.Unmarshal(policy, &pins) == nil {
		count := 0
		for _, producers := range pins {
			count += len(producers)
		}
		s.add(apicontract.SettingSourcePins, count)
	} else {
		s.add(apicontract.SettingSourcePins, "unavailable")
	}
}

func (s *settingsRows) observations(ctx context.Context, a serverAdministration, parts []apicontract.PartStatus) {
	s.logRetention(ctx, a)
	seal := "unavailable"
	for _, p := range parts {
		if p.Name == "secret store" {
			seal = p.DisplayReason
			if p.Ready {
				seal = "unsealed"
			}
		}
	}
	s.observe("store state", seal)
	if a.owner.c.store != nil {
		stats, err := a.owner.c.store.InstallationStats(ctx)
		if err == nil {
			s.observe(apicontract.SettingRegisteredUpstreams, stats.Upstreams)
			s.observe(apicontract.SettingRegisteredRepositories, stats.Repositories)
			last := "never"
			if !stats.LastBackup.IsZero() {
				last = stats.LastBackup.UTC().Format(time.RFC3339Nano)
			}
			s.observe("last backup", last)
		} else {
			for _, name := range []string{apicontract.SettingRegisteredUpstreams, apicontract.SettingRegisteredRepositories, "last backup"} {
				s.observe(name, "unavailable")
			}
		}
	}
}

func (rows *settingsRows) installation(s installationSettings) {
	rows.add(apicontract.SettingPodDefaults, onOff(s.PodDefaults))
	rows.add(apicontract.SettingLinkLocalFilter, onOff(s.LinkLocalFilter))
	rows.add("Pod Security", s.PodSecurity)
	mode := "external"
	if s.BundledStore {
		mode = "bundled"
	}
	rows.add(apicontract.SettingStoreMode, mode)
	rows.add(apicontract.SettingHTTPSNodePort, s.HTTPSNodePort)
	rows.add(apicontract.SettingSSHNodePort, s.SSHNodePort)
	rows.add("source plugin image", s.SourceImage)
	rows.add("Argo controller image", s.ControllerImage)
	rows.add("Argo executor image", s.ExecutorImage)
	if s.BundledStore {
		rows.add("store image", s.StoreImage)
	} else {
		rows.add("store image", "external")
	}
	rows.add(apicontract.SettingDataSize, s.DataSize)
	rows.add(apicontract.SettingTmpSize, s.TmpSize)
}

func onOff(value bool) string {
	if value {
		return "on"
	}
	return "off"
}

func (s *settingsRows) logRetention(ctx context.Context, a serverAdministration) {
	if a.owner.c.logs != nil {
		usage, err := a.owner.c.logs.Inventory(ctx, a.owner.c.clock.Now)
		if err == nil {
			s.observe("retained log bytes", usage.RetainedBytes)
			s.observe("log accounting complete", usage.Complete)
			s.observe("log evictions", usage.Evictions)
			s.observe("log trims refused", usage.TrimsRefused)
			s.observe("log budget excess bytes", max(int64(0), usage.RetainedBytes-usage.BudgetBytes))
			warning := "none"
			if usage.RetainedBytes >= usage.BudgetBytes-usage.BudgetBytes/5 {
				warning = "Retained logs at 80% of budget or more."
			}
			evicted, proofErr := a.owner.c.store.ProofLogsEvicted(ctx)
			if proofErr != nil {
				warning = "Proof log retention unavailable."
			} else if evicted {
				warning = "Protected proof logs evicted; raise logs.retention_budget_bytes."
			}
			s.observe("log retention warning", warning)
		} else {
			for _, name := range []string{"retained log bytes", "log evictions", "log trims refused", "log budget excess bytes", "log accounting complete", "log retention warning"} {
				s.observe(name, "unavailable")
			}
		}
	}
}
