# One reviewed patch

At the last hold before final resume, read the complete combined patch with run_patch.
Use id, optional step, sha256, byte_offset and max_bytes; patch is inline source.
Pages are at most 64 KiB; bind byte_offset to next_byte_offset and the first sha256;
never mix snapshots or use a partial patch. Reads never resume or release.
Confirm its sha256 against the final run_get patch_digest; if different, read the final patch.
Patch reads require the same current authority as run_hold_exec; a notice grants none.
Export uses each contributing step's secret routes and grants; unrelated grants do not block it.
Patch-only exports contain submitted bytes, never workspace scans. Configured exact matching checks
the whole patch, including headers and page boundaries; encoded or transformed secrets evade it.
Never print secrets or matches.
Declare secret flows through shared storage; undeclared copies cannot be certified safe for export.
Export failure never refuses resume: its note names the blocked step. Combined export needs
all parts; read the rest by step.
Sealed patches stay in private, bounded checkpoints for 24 hours after finish, across collection,
native loss and restart. Reads verify digests and authority. Missing or corrupt bytes refuse.
Keep the local copy before resuming; stop if unavailable. Historical metadata promises no bytes.
Binary files use the same path and size checks.
Unsupported files or bounds refuse whole patches.
Never truncate or bypass a refusal. Apply and verify at base_commit C in a clean checkout.
Show the complete patch to the person for review before committing, including additions,
deletions and executable-bit changes. Make ONE fix commit F; push with -o oberth.run=1 for
fresh unassisted RF, with no overlay, cycles or resumed origin.
Return to SKILL.md to observe and promote RF.
Oberth never commits, schedules, queues or retries this loop on its own.
