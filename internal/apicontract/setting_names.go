package apicontract

const (
	SettingNamespace              = "namespace"
	SettingPipelineNamespace      = "pipeline namespace"
	SettingHTTPSNodePort          = "HTTPS node port"
	SettingSSHNodePort            = "SSH node port"
	SettingSSHPort                = "SSH port"
	SettingServerURL              = "server URL"
	SettingParallelRuns           = "parallel runs"
	SettingPodDefaults            = "Pod defaults"
	SettingLinkLocalFilter        = "link-local egress filter"
	SettingSourcePins             = "source pins"
	SettingStoreMode              = "store mode"
	SettingLogBytes               = "log bytes per run"
	SettingRetainedTasks          = "retained Tasks per identity"
	SettingScheduleEntries        = "schedule entries"
	SettingAssistDefault          = "branch assist default"
	SettingAssistTTL              = "assist TTL seconds"
	SettingAssistDefaultTTL       = "default assist TTL seconds"
	SettingDataSize               = "data volume size"
	SettingTmpSize                = "temporary volume size"
	SettingDatabaseFile           = "database file"
	SettingBackupMaxBytes         = "backup database limit bytes"
	SettingRegisteredUpstreams    = "registered upstreams"
	SettingRegisteredRepositories = "registered repositories"
)

func InstallationChoiceNames() []string {
	return []string{
		SettingNamespace,
		SettingPipelineNamespace,
		SettingHTTPSNodePort,
		SettingSSHNodePort,
		SettingSSHPort,
		SettingServerURL,
		SettingParallelRuns,
		SettingPodDefaults,
		SettingLinkLocalFilter,
		SettingSourcePins,
		SettingStoreMode,
		SettingLogBytes,
		SettingRetainedTasks,
		SettingScheduleEntries,
		SettingAssistTTL,
		SettingAssistDefault,
		SettingAssistDefaultTTL,
		SettingDataSize,
		SettingTmpSize,
		SettingDatabaseFile,
		SettingBackupMaxBytes,
	}
}
