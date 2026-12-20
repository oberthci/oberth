# Coder flow after trunk activation

Use after v0.30.24 is live and the promotion policy is on the default branch.
Work on a topic branch in a bound uplink checkout. Reuse authorization already
given for the concrete action; obtain any missing consent before mutations.
Load the installed oberth-ci skill and its [fix/resume reference](../../internal/api/skills/oberth-ci/references/fix-resume.md).

Push the branch; fix-resume is on by default for eligible branch steps.
Add `-o oberth.assist=0` to opt out. Save the exact run ID from the receipt:
```sh
git push oberth HEAD:refs/heads/<branch> -o oberth.run=1
```
Set RUN_ID to that receipt's ID. Keep these active in separate shells:
```sh
oberth run wait "$RUN_ID"
oberth log "$RUN_ID"
```
Wait completion alone is not a pass: read the verdict. For live fixes:
```sh
oberth run wait "$RUN_ID" --until held
oberth run hold list "$RUN_ID"
```
Set STEP and HOLD_GENERATION from the current list; use the exact step name.
Inspect and fix live, then explicitly rerun the saved authored command:
```sh
oberth run hold exec "$RUN_ID" --step "$STEP" --argv '["pwd"]'
oberth run hold exec "$RUN_ID" --step "$STEP" --argv '["sh","-eu","-c","<reviewed-fix-command>"]'
oberth run resume "$RUN_ID" --step "$STEP" --hold-generation "$HOLD_GENERATION"
```
Repeat with each current generation. For a committed fix, push without a run, then add the full commit to the resume.
Never print secrets or the environment. Replace source via a sibling file and mv.
Before final resume, save and review every page of the combined patch:
```sh
oberth run patch "$RUN_ID" --step "$STEP" -o json
oberth run patch "$RUN_ID" --step "$STEP" --sha256 "$PATCH_SHA256" --byte-offset "$NEXT_BYTE_OFFSET" -o json
```
Bind continuations to the first sha256; preserve the complete local patch copy.
After the run finishes, compare it with run_get's final patch_digest:
```sh
oberth run get "$RUN_ID" -o json
```
If changed, read and review the complete final patch; if unavailable, stop.
Apply the complete reviewed patch at base_commit in a clean local checkout,
verify it and make ONE clean fix commit. Then request fresh unassisted CI:
```sh
git add -- <reviewed-paths>
git commit -m '<fix summary>'
git push oberth HEAD:refs/heads/<branch> -o oberth.run=1 -o oberth.assist=0
oberth run wait <fresh-run-id>
oberth run get <fresh-run-id> -o json
oberth issue append <issue-id> --text 'READY: <full-commit-sha>; run <fresh-run-id>; <checks>'
```
Mark READY only for the exact fresh passed, unassisted commit. A run that held,
was inspected or resumed is never evidence; zero assist_count alone is insufficient.
Without live fixes, the original exact unassisted pass may supply READY evidence.
The reviewer records its verdict on the issue with `oberth issue append <issue-id> --text '<verdict and evidence>'`.
The coordinator selects reviewed READY heads, fetches main, then batches/promotes:
```sh
hack/train/train.sh --bisect --promote <full-ready-sha> [<full-ready-sha> ...]
```
