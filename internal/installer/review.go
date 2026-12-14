package installer

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stateport"
)

const foreignReview = "Helm revision %d: changed outside Oberth; use reviewed values."

// Detail exposes all reviewed public values separately from the compact approval gate.
func (p *Plan) Detail() []string {
	values, _ := inputs(p.release.chart, p.request.Values, p.choices.Namespace)
	raw, _ := json.MarshalIndent(map[string]any{
		"context": p.choices.Context, "cluster_address": p.address, "cluster_uid": p.uid,
		"images": reviewImages(values), "native_tuning": p.nativeTuningDetail,
		"values": values, "failed_revision_values": p.history.Latest.Values,
		"foreign_revisions": p.history.Foreign,
	}, "", "  ")
	return strings.Split(string(raw), "\n")
}

func reviewImages(values map[string]any) map[string]string {
	return map[string]string{
		"server": reviewImage(values["imageRepository"], values["imageDigest"]),
		"source": reviewImage(values["sourcePluginImageRepository"], values["sourcePluginImageDigest"]),
	}
}

func reviewImage(repository, digest any) string {
	if digest == "unset" {
		return fmt.Sprint(repository) + ":dev"
	}
	return fmt.Sprintf("%v@%v", repository, digest)
}

func review(p *Plan, release string) []string {
	https, ssh := reviewEndpoints(p)
	values, _ := inputs(p.release.chart, p.request.Values, p.choices.Namespace)
	if !p.release.Verified() {
		release += " (unverified local chart)"
	}
	lines := []string{
		"Context: " + p.choices.Context + "; Cluster: " + p.address + " (UID: " + p.uid + ")",
		"Namespaces: serve in " + p.choices.Namespace + " (" + strings.ReplaceAll(p.serverPodSecurity, " (new namespace)", " new") + "), run in " + p.choices.PipelineNamespace + " (" + strings.ReplaceAll(p.podSecurity, " (new namespace)", " new") + ").",
		https, ssh, reviewServicePort(p),
		"Release: " + release,
		reviewResources(p, values),
	}
	lines = append(lines, reviewReachability(p.choices.URL)...)
	if p.choices.WebURLs != nil && len(p.choices.WebURLs) == 0 {
		lines = append(lines, "Additional browser origins: none")
	}
	for _, address := range p.choices.WebURLs {
		lines = append(lines, "Additional browser origin: "+address)
	}
	lines = append(lines, recordedAnswerChanges(p)...)
	if len(p.definitions.Shared) > 0 {
		lines = append(lines, "Workflow definitions: reuse; owner "+strings.Join(p.definitions.Owners, ", "))
	}
	if p.portScope != "" {
		lines = append(lines, p.portScope)
	}
	if p.plugin != "" {
		lines = append(lines, "Login plugin: "+p.plugin)
	}
	lines = append(lines, reviewSettings(p, values)...)
	if values["assistEnabled"] == true {
		lines = append(lines, reviewAssistPermission(p, values))
	}
	lines = append(lines, reviewEgress(p, values)...)
	lines = append(lines, reviewStoreNetwork(p, values)...)
	lines = append(lines, reviewNativeChoices(p, values)...)
	lines = append(lines, reviewSourceDelivery(p, values)...)
	lines = append(lines, reviewLogRetention(values)...)
	lines = append(lines, reviewBackupLimit(p)...)
	lines = append(lines, reviewSourcePins(p.history.Choices.Values, values, p.history.Deployed.Number > 0)...)
	lines = append(lines, "Profile: "+p.directory,
		"Files: save installation.json, admin identity, CA, SSH trust and recovery keys.",
		"Admin: "+p.admin.action+"; Full values: --detail")
	lines = append(lines, reviewHistory(p)...)
	if p.previous.AdminKey != "" && !p.previous.BootstrapPending && !p.choices.keepAdministrator {
		lines = append(lines, "Current administrator key: "+p.previous.AdminKey,
			"Keep each backup's matching admin key offline; rotation prunes local old keys.")
	}
	lines = append(lines, StoreSnapshotHint, BackupLogHint)
	return lines
}

func reviewSettings(p *Plan, values map[string]any) []string {
	var lines []string
	before, _ := inputs(p.release.chart, p.history.Choices.Values, p.choices.Namespace)
	reviewHistoricalRunSizing(before, p.history.Choices.Values)
	origins := statusOrigins(p.choices, p.history.Choices.Values)
	for _, setting := range []struct{ label, section, key, flag, choice string }{
		{"Parallel runs", "runs", "parallel", "--parallel N", ""},
		{"Baseline Pod defaults", "policies", "floor", "--no-pod-defaults", ""},
		{"Bundled store", "secretStore", "bundled", "--external-store URL", ""},
		{"Branch assistance", "assist", "default_on", "--assist-default on|off", apicontract.SettingAssistDefault},
		{"Assist TTL seconds", "assist", "ttl_seconds", "--assist-ttl DURATION", apicontract.SettingAssistTTL},
		{"Default assist TTL seconds", "assist", "default_ttl_seconds", "--assist-default-ttl DURATION", apicontract.SettingAssistDefaultTTL},
	} {
		if setting.choice != "" {
			block, _ := values[setting.section].(map[string]any)
			if _, declared := block[setting.key]; !declared || origins[setting.choice] != "chosen" {
				continue
			}
		}
		value := settingText(values, setting.section, setting.key)
		old := settingText(before, setting.section, setting.key)
		if p.history.Deployed.Number > 0 && old != value {
			value = old + " -> " + value
		}
		line := setting.label + ": " + value + " (" + setting.flag + ")"
		if setting.section == "runs" {
			line = reviewRunSizing(p, values, value)
		}
		if setting.section == "secretStore" && p.history.Deployed.Number == 0 && value == "on" {
			line += "; run oberth backup after installation."
		}
		lines = append(lines, line)
	}
	return compactSettings(lines, values)
}

func compactSettings(lines []string, values map[string]any) []string {
	runs, _ := values["runs"].(map[string]any)
	if joined := lines[0] + "; " + lines[1]; runs["sizing"] == nil && len(joined) <= 80 {
		lines = append([]string{joined}, lines[2:]...)
	}

	return lines
}

func reviewHistory(p *Plan) []string {
	var lines []string
	if p.history.Choices.Number > 0 {
		lines = append(lines, fmt.Sprintf("Saved choices: revision %d (%s)", p.history.Choices.Number, p.history.Choices.Status))
	}
	if p.history.Latest.Status == "uninstalled" {
		lines = append(lines, fmt.Sprintf("Removed revision %d", p.history.Latest.Number))
	} else if p.request.Recovery != nil {
		lines = append(lines, fmt.Sprintf("Interrupted revision %d: retry with this chart", p.request.Recovery.Pending))
	} else if p.history.Latest.Status == "failed" {
		lines = append(lines, fmt.Sprintf("Last revision %d failed; use installer choices", p.history.Latest.Number))
	}
	if len(p.history.Foreign) > 0 {
		lines = append(lines, fmt.Sprintf(foreignReview, p.history.Foreign[len(p.history.Foreign)-1]))
	}
	return lines
}
func settingText(values map[string]any, section, key string) string {
	block, _ := values[section].(map[string]any)
	if section == "runs" && key == "parallel" && block["effectiveParallel"] != nil {
		return fmt.Sprint(block["effectiveParallel"])
	}
	if section == "secretStore" && key == "bundled" && block[key] == false {
		return "external " + fmt.Sprint(block["address"])
	}
	if value, ok := block[key].(bool); ok {
		if value {
			return "on"
		}
		return "off"
	}
	return fmt.Sprint(block[key])
}

func publicHost(address string) string {
	u, _ := url.Parse(address)
	return u.Hostname()
}

func reviewEndpoints(p *Plan) (string, string) {
	old := p.choices
	if hasRevisions(p.history) {
		old = deployedChoices(Choices{}, p.history.Choices.Values)
		if p.history.Choices.Number == 0 && p.history.Latest.Installer() {
			old = deployedChoices(Choices{}, p.history.Latest.Values)
		}
	}
	return fmt.Sprintf("HTTPS: %s -> node port %s", changedAnswer(old.URL, p.choices.URL), changedAnswer(old.HTTPSNodePort, p.choices.HTTPSNodePort)),
		fmt.Sprintf("SSH: %s:%s -> node port %s", changedAnswer(publicHost(old.URL), publicHost(p.choices.URL)), changedAnswer(old.SSHPort, p.choices.SSHPort), changedAnswer(old.SSHNodePort, p.choices.SSHNodePort))
}

func reviewServicePort(p *Plan) string {
	old := p.choices.HTTPSServicePort
	if hasRevisions(p.history) {
		old = servicePort(number(p.history.Choices.Values["servicePort"]))
		if p.history.Choices.Number == 0 && p.history.Latest.Installer() {
			old = servicePort(number(p.history.Latest.Values["servicePort"]))
		}
	} else if p.previous.Namespace != "" {
		old = servicePort(p.previous.HTTPSServicePort)
	}
	return "HTTPS Service port: " + changedAnswer(old, p.choices.HTTPSServicePort) + " (--service-port)"
}
func reviewResources(p *Plan, values map[string]any) string {
	action := "Create/update: "
	if hasRevisions(p.history) {
		action = "Update existing " + p.choices.Namespace + "/oberth: "
	}
	resources := "server, data PVC and policies, controller"
	if settingText(values, "secretStore", "bundled") == "on" {
		resources += ", store"
	}
	return action + resources
}
func changedAnswer(old, next any) string {
	if old != next {
		return fmt.Sprintf("%v -> %v", old, next)
	}
	return fmt.Sprint(next)
}

func reviewReachability(address string) []string {
	host := publicHost(address)
	if loopbackHost(host) {
		return []string{"Loopback address: only this machine can reach it."}
	}
	return nil
}

func reviewLogRetention(values map[string]any) []string {
	var lines []string
	if logs, ok := values["logs"].(map[string]any); ok && logs["retention_budget_bytes"] != nil {
		bytes, _ := logs["retention_budget_bytes"].(int64)
		lines = append(lines, fmt.Sprintf("Log retention: %d bytes (logs.retention_budget_bytes)", bytes))
	}
	return lines
}

func reviewAssistPermission(p *Plan, values map[string]any) string {
	line := fmt.Sprintf("Let %s/oberth exec in %s Pods", p.choices.Namespace, p.choices.PipelineNamespace)
	if settingText(values, "assist", "default_on") == "on" {
		line += fmt.Sprintf("; default %ss holds use run slots.", settingText(values, "assist", "default_ttl_seconds"))
	} else {
		line += "; holds default off."
	}
	return line
}

func reviewBackupLimit(p *Plan) []string {
	values := p.request.Values
	if p.choices.statusOrigins[apicontract.SettingBackupMaxBytes] != "chosen" || values["backup"] == nil {
		return nil
	}
	var backup struct {
		MaxBytes int64 `json:"max_database_bytes"`
	}
	raw, _ := json.Marshal(values["backup"])
	if json.Unmarshal(raw, &backup) != nil {
		return nil
	}
	limit, err := (stateport.Options{MaxBytes: backup.MaxBytes}).Limit()
	if err != nil {
		return nil
	}
	return []string{fmt.Sprintf("Backup database limit: %d bytes (saved; --max-database-bytes)", limit)}
}
