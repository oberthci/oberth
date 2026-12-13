# Issue import
Oberth has no issue exporter. Ask the migration supplier for UTF-8 JSON Lines and `losses.jsonl`.
The supplier converts prior records, lists every conversion/shortening in the loss file, and retains
the previous installation for full text. Never pass the loss file to `issue import`.
## Import order
Partition into nonoverlapping descending ranges: e.g. `issues-001.jsonl` has 301–450,
`issues-002.jsonl` has 151–300, 003 has 1–150. Gaps are OK. Regroup overlaps; renaming won't help.
Use an empty installation before its first CI-enabled push. An installation-wide administrator
dry-runs and imports each file in ascending filename order before starting the next:

```sh
oberth issue import issues-001.jsonl --dry-run
oberth issue import issues-001.jsonl
oberth issue import issues-002.jsonl --dry-run
oberth issue import issues-002.jsonl
```

A dry run validates records and existing numbers, writes nothing, and says "No issues imported."
Each file is atomic; open and closed issues keep their numbers. Importing the highest range first
advances native numbering beyond the whole export, avoiding later-file collisions even if native
issues are created between imports. This reserves nothing for arbitrary later exports. An existing
number refuses the whole file unless it is an exact complete semantic replay: "already imported"
preserves local edits. Record order and JSON whitespace do not matter; history array order does.
After a lost reply, repeat the same file to discover its result.
## Copyable record
[issues-001.jsonl](examples/issues-001.jsonl) has a count header and a closed issue with body,
upstream, author, closer and ordered comment/state history. Replace its values with source records.
Each record with its history uses one line. [IssueImportRecord](../internal/model/issue_import.go),
IssueImportHeader and IssueHistory define the format; the server uses its strict JSON decoder.

The header declares the exact positive count. Each issue needs a unique integer `id` in
1–9223372036854775806, nonblank `title`, optional single-line `short_title`
(at most 60 characters; empty clears), `state` (`open` or `closed`), and nonzero RFC3339
`created_at`. Use actual source numbers; the maximum leaves room for only one native issue.
Use `repo add --upstream <name>` before import, or map every source name with `--upstream <local>`;
keep that mapping on replay. Map empty or `global` explicitly. Closed issues require `closed_at`;
open issues omit it or use null. Optional `body`, `author` and `closer`
preserve source text, never credentials. Source attribution stays distinct after local edits.
Omitted `kind`, `work_status` and `occurrences` default to `manual`, empty and 1. Work status
accepts empty, `review`, or `waiting` with a required `waiting_reason`. `updated_at` defaults to the
latest supplied time. Supplied timestamps/offsets survive; history is never sorted by time. History
entries have `kind` (`comment`, `append`, `state`), nonzero `at`, author, optional `text`, and
`state` (`open`, `closed`) only for state entries. Missing attribution/text stays empty.
## Conversions, loss and limits
Only manual issues import. Convert CI issues to manual, starting the body with the original
repository/ref. Record kind changes and original selectors once per issue in the loss file. Later
native failed CI creates a separate issue. Limits: **1048576 bytes per file and encoded request**,
**131072 per line** and **131072 per authored issue**, including history/provenance. Operational
leases are stored separately. Escaping can enlarge requests. Oberth never truncates. Reserve
4096 bytes for lifecycle metadata; shorten to 126976 projected bytes, retaining body first, then
newest history. Drop oldest entries without reordering survivors. End the body by saying it was
shortened at export and full text remains in the previous installation under the same number.
[Losses](examples/losses.jsonl) aren't input:
```json
{"id":17,"original_bytes":150000,"kept_bytes":126976,"entries_dropped":2,
 "original_body_bytes":140000,"kept_body_bytes":120000,
 "full_text_location":"previous installation, issue 17"}
```

Blank lines, null, arrays, extra fields, invalid UTF-8, trailing JSON and duplicate numbers refuse.
Final newline is optional; field names ignore case; last duplicates win; null acts as omission.
Refusals name the line and known number; known refusals say "No issues imported." Replay is safe.
