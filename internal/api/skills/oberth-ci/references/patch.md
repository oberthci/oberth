# One reviewed patch

At the last hold before final resume, read the complete combined patch with run_patch.
It takes id, optional step, sha256, byte_offset and max_bytes; select one hold if several exist.
It returns base_commit, sha256, version, files, bytes, complete, available, patch, next_byte_offset.
patch is inline source.
Pages are at most 64 KiB; bind continuations to the first sha256 and next_byte_offset as
byte_offset; never mix snapshots or use a partial patch. Reads never resume or release.
Keep the complete local copy. Confirm its sha256 against the final run_get
patch_digest; if different, read and review the complete final patch. Stop if the copy is
unavailable.
Patch reads require the same current authority as run_hold_exec, rechecked each page; run_get
access or a notice grants none. Exact run-secret matching checks the whole patch before any page,
including headers and page boundaries; encoded, transformed or undeclared secrets are not detected.
Never print secret values or matches.
Sealed patches stay in private, bounded checkpoints for 24 hours after finish, across collection,
native loss and restart. Sealing checks run secrets; reads verify that digest and current authority.
An unavailable secret check refuses sealing. Missing or corrupt bytes refuse;
historical sealed metadata promises no retained bytes. Keep the local copy before resuming.
Revert the binary change before release and request the patch again. Unsupported files or exceeded
bounds refuse the whole patch; never truncate or bypass a refusal.
Apply and verify at base_commit C in a clean local checkout. Show the complete patch to the person
for review before committing, including additions, deletions and executable-bit changes.
Make ONE fix commit F from the reviewed patch; push with -o oberth.run=1 for fresh unassisted RF.
RF must have no overlay, cycles or resumed origin. Return to SKILL.md to observe and promote RF.
Oberth never commits, schedules, queues or retries this loop on its own.
