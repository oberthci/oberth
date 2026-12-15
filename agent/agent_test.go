// Package agent_test exercises the instruction and verified fetch contracts.
// Spec: docs/plans/c12-agent-client.md#inspections
package agent_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/testwait"
)

// Covers: REQ-C12-001
func TestAgentRegistrationContract(t *testing.T) {
	t.Parallel()
	runAgentContracts(t, "test_guidance", "test_evidence_guard")
}

// Covers: REQ-C12-003
func TestAtomicCliInstallationContract(t *testing.T) {
	t.Parallel()
	runAgentContracts(t, "test_fetch_install")
}

// Full Python case inventory (each name below has the test_ prefix).
// test_fetch runs here and again in the relocated checkout; test_fetch_support
// runs here; test_fetch_install, test_guidance and test_evidence_guard run there.
// test_fetch.FetchContract:
//   - standalone_c13_inventory_and_base64_bundle_install_without_execution
//   - signed_unrelated_entries_are_ignored
//   - wrong_signature_checksum_and_truncation_preserve_current
//   - redirects_off_the_release_hosts_are_refused
//   - redirects_to_the_asset_host_are_followed
//   - tampered_bytes_and_long_chains_after_redirect_are_refused
//   - selected_artifact_refuses_missing_duplicate_or_invalid_digest
//   - available_downloaders_and_checksums_work
//   - old_curl_is_used_without_a_version_gate
//   - named_missing_prerequisites_refuse_in_one_line
//   - unsafe_version_never_enters_a_download_path
//   - only_top_level_version_is_selected
//   - nested_version_cannot_supply_or_override_the_root_version
//   - available_downloaders_close_oversized_streams
//   - signed_record_binds_the_requested_version
//   - signed_record_checksum_and_version_are_required
//   - advertised_size_caps_accept_n_refuse_n_plus_one
//   - placeholder_and_missing_home_refuse_before_network
//   - supported_shells_agree
//   - embedded_release_key_contract
//   - damaged_key_refuses_before_download
//   - latest_refuses_downgrade_but_explicit_version_allows_it
//   - latest_allows_equal_and_newer_versions
//   - signed_suffix_releases_install_explicitly
//   - fetch_version_uses_the_release_grammar
//
// test_fetch_support.ToolSelection:
//   - missing_downloader_and_checksum_each_record_a_named_skip
//   - all_installed_tools_run_without_skips
//   - no_installed_variant_still_fails_after_named_skips
//   - repeated_tool_paths_do_not_repeat_variant_skips
//
// test_portability.PortabilityContract:
//   - unrelated_home_and_checkout_path
//
// test_portability.PortabilityRunner:
//   - independent_suites_share_checkout_and_cli
//
// test_fetch_install.InstallContract:
//   - path_notice_only_when_install_directory_is_absent
//   - existing_client_reports_version_and_requires_force_for_explicit_replacement
//   - unidentified_existing_binary_requires_force_without_execution
//   - unwritable_folder_has_its_own_reason
//   - atomic_publication_failure_preserves_current
//   - foreign_directory_is_kept_and_cleans_owned_lock
//   - live_owner_serializes_and_publishes_complete_verified_bytes
//   - catchable_exits_release_the_lock
//   - dead_owner_after_sigkill_is_taken_over
//
// test_guidance.GuidanceContract:
//   - evidence_wording_copies
//   - evidence_corpus_has_no_contradictions
//   - evidence_contradictions_are_rejected
//   - release_delegation_documents_exact_repository_scope
//   - patch_guidance_matches_inline_delivery
//   - hold_guidance_distinguishes_default_offers_from_explicit_opt_in
//   - process_refusal_stats_keep_distinct_remedies
//   - next_advice_preserves_consent_and_evidence
//   - next_terminal_retry_uses_the_stable_manual_route
//   - operator_help_requires_additional_failure_detail
//   - reported_times_keep_their_timezone
//   - install_summary_keeps_both_printed_web_signin_lines
//   - registration_requires_a_verified_absolute_executable
//   - commands_and_flags_match_real_cli
//   - installed_skill_has_connection_and_cli_fallback
//   - resume_refusals_without_dispatch_do_not_count
//   - installed_and_server_guidance_keep_evidence_and_hold_rules
//   - live_hold_decisions_use_current_availability_and_command_result
//   - live_repair_before_unassisted_promotion
//   - reviewer_drifts_are_rejected
//   - server_owns_wait_retry_and_assistance_rules
//   - skill_names_the_shipped_resume_mode
//   - current_guidance_removes_live_checkout_handoff
//   - references_are_conditional_and_reused
//   - not_found_troubleshooting_names_both_connections
//   - skill_line_widths
//   - release_origin_snapshot_matches_canonical_constant
//   - origin_generator_rejects_duplicate_assignments_and_missing_constant
//   - message_catalogue_is_complete_and_short
//
// test_evidence_guard.EvidenceGuardContract:
//   - unchanged_text_is_reused_without_skipping_rules_or_mutations
//   - review_forms_share_reader_visible_normalization
//   - all_commonmark_escapes_and_literal_code
//   - reader_normalization_does_not_relax_canonical_copies
//   - formatted_contradictions_reach_both_guards
//   - code_and_glob_markers_do_not_capture_later_emphasis
//   - partial_command_emphasis_preserves_identifier_underscores
//   - formatted_claim_within_guide_budget_is_rejected
//   - escaped_markdown_commands_reach_both_guards
//   - each_live_evidence_remedy_is_scanned
//   - scoped_exec_permission_remains_valid
//   - canonical_remedies_are_checked_individually
//
// Cases in test_fetch, test_fetch_support and test_portability:
//   - C13 inventory/base64 install without execution; unrelated signed entries.
//   - Bad signature/checksum/truncation preserve current; redirect host allowlist,
//     asset redirects, redirected tampering and long redirect chains.
//   - Missing/duplicate/invalid artifact digests; downloader/checksum variants,
//     old curl and one-line missing prerequisites; all installed tools/no skips,
//     named absent-tool skips, no installed variants and duplicate tool paths.
//   - Unsafe versions; root-only versus nested versions; signed version/checksum
//     binding; oversized streams and exact N/N+1 advertised size limits.
//   - Placeholder/missing HOME; supported shells; embedded and damaged keys.
//   - Latest downgrade refusal and equal/newer versions; explicit downgrades,
//     signed suffix releases and release version grammar.
//   - Independent HOME and checkout paths.
//
// Expected server-run wall time with OBERTH_CLI supplied: about 25 seconds,
// including the relocated suite; independent modules share the CLI fixture.
func TestAgentClientContract(t *testing.T) {
	t.Parallel()
	ctx, binary := agentContractFixture(t)
	for _, module := range []string{"test_fetch", "test_fetch_support", "test_portability"} {
		t.Run(module, func(t *testing.T) {
			t.Parallel()
			runAgentContractModules(t, ctx, binary, module)
		})
	}
}

func TestRunBoxContract(t *testing.T) {
	t.Parallel()
	runAgentContracts(t, "test_run_box")
}

func runAgentContracts(t *testing.T, modules ...string) {
	t.Helper()
	ctx, binary := agentContractFixture(t)
	runAgentContractModules(t, ctx, binary, modules...)
}

func agentContractFixture(t *testing.T) (context.Context, string) {
	t.Helper()
	trackInputs(t)
	// The relocated contract reruns the fetch suite within its own three-minute bound.
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Minute)
	t.Cleanup(cancel)
	binary := os.Getenv("OBERTH_CLI")
	if binary != "" {
		if _, err := os.Stat(binary); err != nil {
			t.Fatalf("shared CLI: %v", err)
		}
	} else {
		binary = filepath.Join(t.TempDir(), "oberth")
		build := exec.CommandContext(ctx, "go", "build", "-p=1", "-o", binary, "./cmd/oberth")
		build.Dir = ".."
		if out, err := build.CombinedOutput(); err != nil {
			t.Fatalf("build real command table: %v\n%s", err, out)
		}
	}
	return ctx, binary
}

func runAgentContractModules(t *testing.T, ctx context.Context, binary string, modules ...string) {
	t.Helper()
	args := append([]string{"-m", "unittest", "-v"}, modules...)
	cmd := exec.CommandContext(ctx, "python3", args...)
	cmd.Env = append(os.Environ(), "TMPDIR="+t.TempDir(), "OBERTH_CLI="+binary)

	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("agent contracts: %v\n%s", err, out)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if summary := lines[len(lines)-1]; strings.Contains(summary, "skipped=") {
		t.Log(summary)
	}
}

func TestAgentRejectsMissingSharedCLI(t *testing.T) {
	directory := t.TempDir()
	missing, marker := filepath.Join(directory, "absent-cli"), filepath.Join(directory, "build-called")
	fakeGo := "#!/bin/sh\n: > \"$AGENT_BUILD_MARKER\"\nexit 97\n"
	if err := testwait.WriteExecutable(filepath.Join(directory, "go"), []byte(fakeGo), 0755); err != nil {
		t.Fatal(err)
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := exec.CommandContext(t.Context(), binary, "-test.run=^TestAgentRegistrationContract$")
	command.Env = append(os.Environ(), "OBERTH_CLI="+missing, "AGENT_BUILD_MARKER="+marker,
		"PATH="+directory+string(os.PathListSeparator)+os.Getenv("PATH"))
	output, err := command.CombinedOutput()
	if err == nil || !strings.Contains(string(output), "shared CLI: stat "+missing) {
		t.Fatalf("missing shared CLI did not refuse before the consumer: %v\n%s", err, output)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("missing shared CLI triggered a fallback build", err)
	}
}

func trackInputs(t *testing.T) {
	t.Helper()
	if _, err := os.ReadFile("../docs/operations.md"); err != nil {
		t.Fatal(err)
	}
	// Child-process file reads must also invalidate the test cache. The CLI
	// and the documentation catalogue draw on many internal packages, so the
	// whole tree is read (about 19 MB) rather than a list that drifts.
	for _, root := range []string{".", "../cmd/oberth", "../internal", "../docs", "../README.md", "../AGENTS.md", "../hack/train", "../hack/test_docs.py", "../hack/release-origin.py"} {
		err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() {
				if entry.Name() == "__pycache__" {
					return filepath.SkipDir
				}
				return nil
			}
			_, err = os.ReadFile(path)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	// Include the owner pin, including its unprovisioned contents, in the cache.
	if _, err := os.ReadFile("../internal/releaseverify/release-cosign.pub"); err != nil {
		t.Fatal(err)
	}
}
